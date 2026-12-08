package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrNoJSON: the response holds no valid JSON object or array.
var ErrNoJSON = errors.New("llm: no JSON in response")

// ExtractJSON returns the first valid JSON object or array in an LLM answer,
// tolerating markdown fences and prose before or after it.
func ExtractJSON(text string) (json.RawMessage, error) {
	s := strings.TrimPrefix(text, "\xef\xbb\xbf")
	for from := 0; from < len(s); {
		i := strings.IndexAny(s[from:], "{[")
		if i < 0 {
			break
		}
		start := from + i
		if end := balancedEnd(s, start); end > 0 {
			if span := s[start:end]; json.Valid([]byte(span)) {
				return json.RawMessage(span), nil
			}
		}
		from = start + 1
	}
	return nil, ErrNoJSON
}

// DecodeJSON extracts the JSON of an answer and decodes it into T.
func DecodeJSON[T any](text string) (T, error) {
	var v T
	raw, err := ExtractJSON(text)
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("llm: decode JSON: %w", err)
	}
	return v, nil
}

// balancedEnd returns the index after the bracket matching s[start], or -1.
// Brackets inside JSON strings are skipped.
func balancedEnd(s string, start int) int {
	depth, inStr, escaped := 0, false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case inStr && escaped:
			escaped = false
		case inStr && c == '\\':
			escaped = true
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}
