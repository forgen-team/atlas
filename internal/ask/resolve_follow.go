package ask

import (
	"fmt"
	"regexp"
)

// 함수 본문을 읽어야 답이 나오는 unknown 은 그 함수가 부르는 함수도 따라 읽는다.
// 읽은 줄에서 호출된 이름을 뽑아 심볼 색인에서 정의를 찾고(부른 파일, 같은 저장소,
// 다른 저장소 순), 그 정의가 부르는 함수까지 깊이 2로 근거에 더한다.

// Bounds of following calls for one unknown.
const (
	followDepth         = 2  // calls followed from the code an unknown names
	maxFollowPerSpan    = 6  // callees taken from one read range
	maxFollowPerUnknown = 16 // definitions read by following calls
)

// reCall is a called name: name( or name<T>(.
var reCall = regexp.MustCompile(`([\p{L}_$][\p{L}\p{N}_$]*)\s*(?:<[^()<>]*>)?\(`)

// notCallee are keywords and the language's and frameworks' own functions:
// no definition of them in the code base answers anything.
var notCallee = map[string]bool{}

func init() {
	for _, w := range []string{
		"if", "for", "while", "switch", "return", "catch", "function", "typeof", "new", "await", "async", "super", "this", "void", "delete", "in", "of", "do", "else", "case", "throw", "yield", "import", "export", "require", "constructor",
		"console", "log", "warn", "error", "info", "debug", "assert",
		"Number", "String", "Boolean", "Array", "Object", "Math", "JSON", "Date", "Promise", "Error", "Set", "Map", "Symbol", "RegExp", "BigInt",
		"parseInt", "parseFloat", "isNaN", "isFinite", "setTimeout", "clearTimeout", "setInterval", "clearInterval", "structuredClone",
		"map", "filter", "reduce", "forEach", "find", "findIndex", "findLast", "some", "every", "push", "pop", "shift", "unshift", "includes", "indexOf",
		"join", "split", "slice", "splice", "concat", "sort", "reverse", "flat", "flatMap", "fill", "at",
		"keys", "values", "entries", "set", "get", "has", "add", "clear", "assign", "from", "isArray", "freeze",
		"toString", "toFixed", "trim", "replace", "replaceAll", "startsWith", "endsWith", "toLowerCase", "toUpperCase", "padStart", "padEnd", "match", "test", "exec",
		"then", "finally", "resolve", "reject", "all", "allSettled", "race", "stringify", "parse", "max", "min", "abs", "round", "floor", "ceil", "sum",
		"ref", "computed", "reactive", "watch", "watchEffect", "defineProps", "defineEmits", "defineExpose", "withDefaults", "nextTick", "emit", "$emit", "t", "$t",
		"onMounted", "onUnmounted", "onBeforeMount", "onBeforeUnmount", "useRoute", "useRouter", "useStore", "inject", "provide", "toRef", "toRefs", "unref", "isRef",
		"useState", "useEffect", "useMemo", "useCallback", "useRef", "useContext",
		"describe", "it", "expect", "beforeEach", "afterEach",
		"len", "make", "append", "panic", "fmt", "Errorf", "Sprintf", "Printf",
	} {
		notCallee[w] = true
	}
}

// callees are the names called in lines s of a file (in order, each once),
// keywords and built-ins left out.
func callees(lines []string, s span) []string {
	var out []string
	for i := max(s.start, 1); i <= s.end && i <= len(lines); i++ {
		for _, m := range reCall.FindAllStringSubmatch(lines[i-1], -1) {
			name := m[1]
			if notCallee[name] || len([]rune(name)) < 3 || contains(out, name) {
				continue
			}
			out = append(out, name)
		}
	}
	return out
}

// defs finds where a called name is defined (a symbol with lines): in the
// caller's file first, then its repository, then the other repositories of
// the pack; noise (tests, generated files) left out.
func (r *reader) defs(name string, from codeSite) ([]codeSite, error) {
	if len(r.snapshots) == 0 {
		return nil, nil
	}
	in, args := r.in()
	rows, err := r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path, s.source_id, y.symbol_path, y.start_line, COALESCE(y.end_line, y.start_line) FROM symbols y JOIN files f ON f.id = y.file_id JOIN snapshots s ON s.id = f.snapshot_id
		WHERE f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL AND y.name = ? AND y.start_line > 0
		ORDER BY (f.snapshot_id = ? AND f.path = ?) DESC, f.snapshot_id = ? DESC, f.path, y.start_line LIMIT 8`,
		append(args, name, from.snapshot, from.path, from.snapshot)...)
	if err != nil {
		return nil, fmt.Errorf("ask: resolve definition %q: %w", name, err)
	}
	defer rows.Close()
	var out []codeSite
	for rows.Next() {
		var s codeSite
		var src string
		if err := rows.Scan(&s.snapshot, &s.path, &src, &s.symbol, &s.start, &s.end); err != nil {
			return nil, err
		}
		if r.nf != nil && r.nf.Evidence(src, s.path) != "" {
			continue
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
