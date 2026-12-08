// Command parserpoc measures tree-sitter backends on real repositories (atlas D1).
//
//	go run . -backend cgo|wasm|pure -workers 8 -out out/cgo.tsv <repo>...
//
// Sources are read into memory first; only parse + full tree walk is timed.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	langTS  = 0
	langTSX = 1
)

type input struct {
	path string
	lang int
	src  []byte
}

// Stats are what a later extractor needs to trust: shape of the whole tree.
type Stats struct {
	Nodes, Errors, Missing int
	Kinds                  [len(symbolKinds)]int
}

// symbolKinds are the declaration-like nodes S4 will turn into symbols/edges.
var symbolKinds = [...]string{
	"function_declaration", "generator_function_declaration", "class_declaration",
	"abstract_class_declaration", "method_definition", "interface_declaration",
	"type_alias_declaration", "enum_declaration", "import_statement", "export_statement",
	"call_expression", "arrow_function", "variable_declarator",
}

var kindIndex = func() map[string]int {
	m := map[string]int{}
	for i, k := range symbolKinds {
		m[k] = i
	}
	return m
}()

func (s *Stats) visit(kind string, isErr, isMissing bool) {
	s.Nodes++
	if isErr {
		s.Errors++
	}
	if isMissing {
		s.Missing++
	}
	if i, ok := kindIndex[kind]; ok {
		s.Kinds[i]++
	}
}

// Symbols counts declarations only (no calls/arrows/imports).
func (s Stats) Symbols() int {
	n := 0
	for i, k := range symbolKinds {
		if strings.HasSuffix(k, "_declaration") || k == "method_definition" {
			n += s.Kinds[i]
		}
	}
	return n
}

// worker parses one file at a time; each goroutine owns one.
type worker interface {
	parse(lang int, src []byte) (Stats, error)
	close()
}

var backends = map[string]func() (worker, error){}

type result struct {
	path string
	st   Stats
	dur  time.Duration
	err  error
}

func main() {
	backend := flag.String("backend", "cgo", "cgo | wasm | pure")
	workers := flag.Int("workers", runtime.NumCPU(), "parallel parsers")
	out := flag.String("out", "", "per-file TSV output")
	limit := flag.Int("limit", 0, "parse only the first N files (0 = all)")
	flag.Parse()
	newWorker, ok := backends[*backend]
	if !ok {
		log.Fatalf("backend %q not built in (cgo needs CGO_ENABLED=1)", *backend)
	}

	t0 := time.Now()
	var inputs []input
	for _, repo := range flag.Args() {
		in, err := collect(repo)
		if err != nil {
			log.Fatal(err)
		}
		inputs = append(inputs, in...)
	}
	if *limit > 0 && *limit < len(inputs) {
		inputs = inputs[:*limit]
	}
	var totalBytes int
	for _, in := range inputs {
		totalBytes += len(in.src)
	}
	log.Printf("read %d files, %.1f MB in %s", len(inputs), float64(totalBytes)/1e6, time.Since(t0).Round(time.Millisecond))

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	tInit := time.Now()
	ws := make([]worker, *workers)
	for i := range ws {
		w, err := newWorker()
		if err != nil {
			log.Fatalf("init worker: %v", err)
		}
		ws[i] = w
	}
	initDur := time.Since(tInit)

	results := make([]result, len(inputs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	tParse := time.Now()
	for _, w := range ws {
		wg.Add(1)
		go func(w worker) {
			defer wg.Done()
			for i := range jobs {
				s := time.Now()
				st, err := w.parse(inputs[i].lang, inputs[i].src)
				results[i] = result{inputs[i].path, st, time.Since(s), err}
			}
		}(w)
	}
	for i := range inputs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	parseDur := time.Since(tParse)
	for _, w := range ws {
		w.close()
	}

	var after runtime.MemStats
	runtime.ReadMemStats(&after)

	var sum Stats
	var failed, withErr int
	for _, r := range results {
		if r.err != nil {
			failed++
			log.Printf("FAIL %s: %v", r.path, r.err)
			continue
		}
		sum.Nodes += r.st.Nodes
		sum.Errors += r.st.Errors
		sum.Missing += r.st.Missing
		for i := range sum.Kinds {
			sum.Kinds[i] += r.st.Kinds[i]
		}
		if r.st.Errors+r.st.Missing > 0 {
			withErr++
		}
	}
	slow := append([]result(nil), results...)
	sort.Slice(slow, func(i, j int) bool { return slow[i].dur > slow[j].dur })
	var top []string
	for _, r := range slow[:min(5, len(slow))] {
		top = append(top, fmt.Sprintf("%s %s", r.dur.Round(time.Millisecond), r.path))
	}
	kinds := map[string]int{}
	for i, k := range symbolKinds {
		kinds[k] = sum.Kinds[i]
	}
	summary := map[string]any{
		"backend": *backend, "workers": *workers, "files": len(inputs), "mb": float64(totalBytes) / 1e6,
		"init_ms": initDur.Milliseconds(), "parse_ms": parseDur.Milliseconds(),
		"nodes": sum.Nodes, "error_nodes": sum.Errors, "missing_nodes": sum.Missing,
		"files_with_errors": withErr, "failed": failed, "symbols": sum.Symbols(), "kinds": kinds,
		"go_heap_total_alloc_mb": float64(after.TotalAlloc-before.TotalAlloc) / 1e6,
		"go_sys_mb":              float64(after.Sys) / 1e6,
		"slowest":                top,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(summary); err != nil {
		log.Fatal(err)
	}
	if *out != "" {
		if err := writeTSV(*out, results); err != nil {
			log.Fatal(err)
		}
	}
}

func writeTSV(path string, results []result) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	sorted := append([]result(nil), results...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].path < sorted[j].path })
	var b bytes.Buffer
	for _, r := range sorted {
		fmt.Fprintf(&b, "%s\t%d\t%d\t%d\t%d\n", r.path, r.st.Nodes, r.st.Errors+r.st.Missing, r.st.Symbols(), r.st.Kinds[kindIndex["call_expression"]])
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// collect lists tracked TS/JS/Vue files with `git ls-files` (same rule as the S3 connector).
func collect(repo string) ([]input, error) {
	cmd := exec.Command("git", "-C", repo, "ls-files", "-z")
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files %s: %w", repo, err)
	}
	name := filepath.Base(repo)
	var out []input
	for _, rel := range strings.Split(string(raw), "\x00") {
		ext := strings.ToLower(filepath.Ext(rel))
		lang := -1
		switch ext {
		case ".ts", ".mts", ".cts":
			lang = langTS
		case ".tsx", ".js", ".jsx", ".mjs", ".cjs":
			lang = langTSX
		case ".vue":
			lang = langTSX // replaced by the <script lang> below
		}
		if lang < 0 {
			continue
		}
		src, err := os.ReadFile(filepath.Join(repo, rel))
		if err != nil {
			log.Printf("skip %s/%s: %v", name, rel, err) // submodule dirs, deleted files
			continue
		}
		if ext == ".vue" {
			src, lang = vueScript(src)
		}
		out = append(out, input{path: name + "/" + rel, lang: lang, src: src})
	}
	return out, nil
}

var scriptRe = regexp.MustCompile(`(?s)<script\b([^>]*)>(.*?)</script>`)
var langAttrRe = regexp.MustCompile(`\blang\s*=\s*["']?(\w+)`)

// vueScript joins the SFC's <script> blocks. Line offsets are not kept (PoC only).
func vueScript(src []byte) ([]byte, int) {
	lang := langTSX
	var b bytes.Buffer
	for _, m := range scriptRe.FindAllSubmatch(src, -1) {
		if l := langAttrRe.FindSubmatch(m[1]); l != nil && string(l[1]) == "ts" {
			lang = langTS
		}
		b.Write(m[2])
		b.WriteByte('\n')
	}
	return b.Bytes(), lang
}
