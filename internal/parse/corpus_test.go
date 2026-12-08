package parse

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestCorpus parses every TS/JS/Vue file tracked by the git repositories in
// ATLAS_PARSE_CORPUS (path-list separated) with ATLAS_PARSE_WORKERS workers
// (default 8), twice, and reports time, files and files with error ranges.
// ATLAS_PARSE_TSV, if set, receives "path<TAB>nodes<TAB>error ranges" per file
// (for comparing grammar builds).
//
//	ATLAS_PARSE_CORPUS=~/repo/a:~/repo/b go test -run TestCorpus -v ./internal/parse
func TestCorpus(t *testing.T) {
	dirs := filepath.SplitList(os.Getenv("ATLAS_PARSE_CORPUS"))
	if len(dirs) == 0 {
		t.Skip("set ATLAS_PARSE_CORPUS to run")
	}
	workers := 8
	if v := os.Getenv("ATLAS_PARSE_WORKERS"); v != "" {
		var err error
		if workers, err = strconv.Atoi(v); err != nil {
			t.Fatal(err)
		}
	}
	files, size := loadCorpus(t, dirs)
	start := time.Now()
	p, err := NewPool(workers)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}()
	t.Logf("files %d, %.1f MB, workers %d, pool ready %v", len(files), float64(size)/1e6, workers, time.Since(start))
	var first []fileResult
	for run := 1; run <= 2; run++ {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		before := ms.TotalAlloc
		start := time.Now()
		res := parseCorpus(t, p, files, workers)
		elapsed := time.Since(start)
		runtime.ReadMemStats(&ms)
		var nodes, errFiles int
		for _, r := range res {
			nodes += r.nodes
			if r.errRanges > 0 {
				errFiles++
			}
		}
		t.Logf("run %d: %v, nodes %d, files with errors %d (%.1f%%), go alloc %d MB",
			run, elapsed.Round(time.Millisecond), nodes, errFiles, 100*float64(errFiles)/float64(len(files)), (ms.TotalAlloc-before)>>20)
		if run == 1 {
			first = res
			writeTSV(t, files, res)
		} else if !equalResults(first, res) {
			t.Error("second run differs from the first")
		}
	}
}

type corpusFile struct {
	path string
	src  []byte
}

type fileResult struct{ nodes, errRanges int }

func loadCorpus(t *testing.T, dirs []string) ([]corpusFile, int) {
	var files []corpusFile
	size := 0
	for _, dir := range dirs {
		out, err := exec.Command("git", "-C", dir, "ls-files", "-z").Output()
		if err != nil {
			t.Fatalf("git ls-files %s: %v", dir, err)
		}
		for _, rel := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
			if _, ok := LangForPath(rel); !ok && !strings.EqualFold(filepath.Ext(rel), ".vue") {
				continue
			}
			path := filepath.Join(dir, rel)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			files = append(files, corpusFile{path, src})
			size += len(src)
		}
	}
	return files, size
}

func parseCorpus(t *testing.T, p *Pool, files []corpusFile, workers int) []fileResult {
	res := make([]fileResult, len(files))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				r, err := parseFile(p, files[i])
				if err != nil {
					mu.Lock()
					firstErr = err
					mu.Unlock()
					continue
				}
				res[i] = r
			}
		})
	}
	for i := range files {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	return res
}

func parseFile(p *Pool, f corpusFile) (fileResult, error) {
	type unit struct {
		lang Lang
		src  []byte
	}
	var units []unit
	if lang, ok := LangForPath(f.path); ok {
		units = []unit{{lang, f.src}}
	} else {
		for _, b := range VueScripts(f.src) {
			units = append(units, unit{b.Lang, b.Src})
		}
	}
	var r fileResult
	for _, u := range units {
		tr, err := p.Parse(context.Background(), u.lang, u.src)
		if err != nil {
			return r, err
		}
		r.nodes += len(tr.Nodes)
		r.errRanges += len(ErrorRanges(tr))
	}
	return r, nil
}

func equalResults(a, b []fileResult) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

func writeTSV(t *testing.T, files []corpusFile, res []fileResult) {
	out := os.Getenv("ATLAS_PARSE_TSV")
	if out == "" {
		return
	}
	lines := make([]string, len(files))
	for i, r := range res {
		lines[i] = fmt.Sprintf("%s\t%d\t%d", files[i].path, r.nodes, r.errRanges)
	}
	sort.Strings(lines)
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
