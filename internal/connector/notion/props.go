package notion

import (
	"fmt"
	"sort"
	"strings"
)

type named struct {
	Name string `json:"name"`
}

type dateValue struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// property is the union of the property types we render; only the field
// named by Type is filled.
type property struct {
	Type           string     `json:"type"`
	Title          []richText `json:"title"`
	RichText       []richText `json:"rich_text"`
	Number         *float64   `json:"number"`
	Select         *named     `json:"select"`
	Status         *named     `json:"status"`
	MultiSelect    []named    `json:"multi_select"`
	People         []named    `json:"people"`
	Files          []named    `json:"files"`
	Date           *dateValue `json:"date"`
	Checkbox       bool       `json:"checkbox"`
	URL            *string    `json:"url"`
	Email          *string    `json:"email"`
	PhoneNumber    *string    `json:"phone_number"`
	CreatedTime    string     `json:"created_time"`
	LastEditedTime string     `json:"last_edited_time"`
	Relation       []struct {
		ID string `json:"id"`
	} `json:"relation"`
	UniqueID *struct {
		Prefix *string `json:"prefix"`
		Number int     `json:"number"`
	} `json:"unique_id"`
	Formula *struct {
		Type    string     `json:"type"`
		String  *string    `json:"string"`
		Number  *float64   `json:"number"`
		Boolean *bool      `json:"boolean"`
		Date    *dateValue `json:"date"`
	} `json:"formula"`
}

// text is the property as one line; "" means nothing to show.
func (p property) text() string {
	switch p.Type {
	case "rich_text":
		return plain(p.RichText)
	case "number":
		return numText(p.Number)
	case "select":
		return namedText(p.Select)
	case "status":
		return namedText(p.Status)
	case "multi_select":
		return names(p.MultiSelect)
	case "people":
		return names(p.People)
	case "files":
		return names(p.Files)
	case "date":
		return dateText(p.Date)
	case "checkbox":
		return map[bool]string{true: "true", false: "false"}[p.Checkbox]
	case "url":
		return strVal(p.URL)
	case "email":
		return strVal(p.Email)
	case "phone_number":
		return strVal(p.PhoneNumber)
	case "created_time":
		return p.CreatedTime
	case "last_edited_time":
		return p.LastEditedTime
	case "unique_id":
		if p.UniqueID == nil {
			return ""
		}
		return fmt.Sprintf("%s-%d", strVal(p.UniqueID.Prefix), p.UniqueID.Number)
	case "formula":
		return p.formula()
	case "relation":
		if len(p.Relation) == 0 {
			return ""
		}
		return fmt.Sprintf("%d개 연결", len(p.Relation))
	}
	return "" // title (the item title), rollup, created_by, … are not shown
}

func (p property) formula() string {
	f := p.Formula
	switch {
	case f == nil:
		return ""
	case f.String != nil:
		return *f.String
	case f.Number != nil:
		return numText(f.Number)
	case f.Boolean != nil:
		return fmt.Sprint(*f.Boolean)
	}
	return dateText(f.Date)
}

func numText(n *float64) string {
	if n == nil {
		return ""
	}
	return fmt.Sprintf("%g", *n)
}

func namedText(n *named) string {
	if n == nil {
		return ""
	}
	return n.Name
}

func names(xs []named) string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, x.Name)
	}
	return strings.Join(out, ", ")
}

func dateText(d *dateValue) string {
	if d == nil {
		return ""
	}
	if d.End != "" {
		return d.Start + " → " + d.End
	}
	return d.Start
}

func strVal(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// frontMatter lists the row's properties (sorted by name, so the text — and
// its hash — is stable) between --- lines. "" when there is nothing to show.
func frontMatter(props map[string]property) string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if v := props[k].text(); v != "" {
			b.WriteString(k + ": " + strings.ReplaceAll(v, "\n", " ") + "\n")
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "---\n" + b.String() + "---"
}

// pageTitle is the text of the page's title property.
func pageTitle(props map[string]property) string {
	for _, p := range props {
		if p.Type == "title" {
			return plain(p.Title)
		}
	}
	return ""
}
