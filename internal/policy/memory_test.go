package policy

import (
	"strings"
	"testing"
	"unsafe"
)

// The Korean words of a file become keys of the snapshot's word index, kept
// for the whole run: a word that is a slice of the file's text would keep
// the whole file in memory (on a large workspace most files have Korean
// words, and the job ran out of a 512MB container). The words are copies.
func TestHangulWordsDoNotPinText(t *testing.T) {
	text := strings.Repeat("// 환자를 접수하면 대기 목록에 넣는다\nconst x = 1\n", 200)
	words := hangulWords(text)
	if len(words) == 0 {
		t.Fatal("no words")
	}
	for _, w := range words {
		if pointsInto(w, text) {
			t.Fatalf("word %q points into the file text", w)
		}
	}
	seen := map[string]bool{}
	addWords(text, seen)
	for w := range seen {
		if pointsInto(w, text) {
			t.Fatalf("index word %q points into the file text", w)
		}
	}
}

// pointsInto reports whether s is a slice of text's memory.
func pointsInto(s, text string) bool {
	start := uintptr(unsafe.Pointer(unsafe.StringData(text)))
	p := uintptr(unsafe.Pointer(unsafe.StringData(s)))
	return p >= start && p < start+uintptr(len(text))
}

// Parallel parses are capped: each worker holds a wasm instance grown to the
// largest file it parsed, so memory follows the worker count, not the CPUs.
func TestWorkersCapped(t *testing.T) {
	if n := workers(); n < 2 || n > maxWorkers {
		t.Errorf("workers %d, want 2..%d", n, maxWorkers)
	}
}
