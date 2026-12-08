package review

import (
	"regexp"
	"strings"
)

// questionTitleMax: a question title (template + comment text) on one list row.
const questionTitleMax = 80

var (
	// reCommentHead is the question template's comment part: "주석 FIXME: " / "Comment TODO: ".
	reCommentHead = regexp.MustCompile(`(?i)(?:Comment|주석) (TODO|FIXME|HACK|XXX|WARN): `)
	// reLeadTag is a tag at the start of the comment text ("FIXME: …", "fixme - …").
	reLeadTag = regexp.MustCompile(`(?i)^(TODO|FIXME|HACK|XXX|WARN)\b[\s:：.,-]*`)
)

// QuestionTitle is a question title as a person reads it: the comment tag
// once ("주석 FIXME: FIXME: x" on cards made before the generator dropped the
// repeat reads "주석 FIXME: x") and the text clipped to one row. Stored titles
// stay as they are; this is the shown form.
func QuestionTitle(title string) string {
	title = oneLine(title)
	if m := reCommentHead.FindStringSubmatchIndex(title); m != nil {
		head, tag, rest := title[:m[1]], title[m[2]:m[3]], title[m[1]:]
		for {
			lm := reLeadTag.FindStringSubmatch(rest)
			if lm == nil || !strings.EqualFold(lm[1], tag) || strings.TrimSpace(rest[len(lm[0]):]) == "" {
				break
			}
			rest = rest[len(lm[0]):]
		}
		title = head + rest
	}
	return clipText(title, questionTitleMax)
}

var (
	// reCodePath: "repo/apps/mobile/src/shared", "repo:src/a/index.ts", "repo/src (own files)".
	reCodePath = regexp.MustCompile(`^([A-Za-z0-9._@-]+)[/:](\S+?)( \([^()]+\))?$`)
	// genericDirs say nothing about what the code is.
	genericDirs = map[string]bool{"src": true, "lib": true, "libs": true, "app": true, "apps": true, "packages": true, "pkg": true, "source": true, "(root)": true,
		"features": true, "components": true, "modules": true}
)

// CodeName is a code path's readable name: the last one or two meaningful
// path parts ("repo/apps/mobile/src/shared" → "mobile › shared"), an index
// file named by its folders, and the repository for a second line. A title
// that is no code path comes back as it is, repo "".
func CodeName(title string) (name, repo string) {
	m := reCodePath.FindStringSubmatch(title)
	if m == nil {
		return title, ""
	}
	repo, suffix := m[1], m[3]
	parts := []string{}
	segs := strings.Split(strings.Trim(m[2], "/"), "/")
	for i, s := range segs {
		if i == len(segs)-1 && strings.HasPrefix(s, "index.") {
			continue
		}
		if s != "" && !genericDirs[strings.ToLower(s)] {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return repo + suffix, repo
	}
	return strings.Join(parts[max(0, len(parts)-2):], " › ") + suffix, repo
}
