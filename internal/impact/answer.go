package impact

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Answer sections (SummaryItem.Section): what a question about a change is answered with.
const (
	SectionImpact  = "impact"  // where the change reaches
	SectionRisk    = "risk"    // what can break, and why
	SectionTest    = "test"    // tests to run or that are missing
	SectionPeople  = "people"  // whom to ask
	SectionDecide  = "decide"  // what to settle before building (from Graph.Forks)
	SectionSummary = "summary" // the direct answer first, in business words
)

// Exchange is an earlier question of the same conversation and its answer.
type Exchange struct {
	Question string
	Answer   []string
}

// answerSystem is the L7 contract for a question on an impact graph.
const answerSystem = `Speak only from the given evidence (E1..En: nodes of the impact graph, files changed together, policy cards, tests, owners).
Answer the user's question about this change. Group the sentences by section:
- "summary": first, 1 or 2 sentences that answer the question directly for a person who does not read code: which business areas the change reaches and what has to be settled first, in business words, with no code identifiers, file names or paths;
- "impact": where the change reaches (business features, screens, APIs, tables);
- "risk": what can break and why (problem points): the input or state that leads there, and what a person or the data then gets;
- "test": tests to check, and changed or reached code no test covers;
- "people": whom to ask;
- "decide": what has to be settled before the change is built — only from the fork candidates named below the evidence, written as an open choice with its precedent, never decided by you.
- Each sentence states one fact and lists at least one evidence id that supports it.
- Start every other sentence with the business place in words (the screen, report or data), then the fact. Name at most two code identifiers in one sentence; the evidence ids point to the rest. Write ordinary values such as payment method names or labels as words, not in backticks.
- Follow the user's narrowing ("leave out payments", "more on this part") within the evidence; do not drop the evidence ids.
- Do not invent numbers, identifiers, paths or names that are not in the evidence. That holds for example values too: a sentence with a made-up one is thrown away, so say the case in words ("a name longer than the column is cut off without an error"). Write identifiers in backticks exactly as in the evidence.
- Never write evidence ids (E1) in the text; name the code, card or person instead.
- Answer in the language the question is written in (below), even when the evidence is in another language.
- Do not restate the link certainty (static, string_match, name_only, history) as something else. Say that an inferred link is inferred.
- When the message says the change is only planned, write about it as a change being considered ("if X changes, …"), never as one already made ("X was changed").
- Of the places the change does alter, reach every layer before going deeper into one: each area or repository of the graph, each shared function the change also calls, each fork candidate, the value places, precedent and registries.
- The evidence holds the code lines of a place with their line numbers. Read them before you write: say what those lines do and how the change alters it, never that a place "may be affected". A place whose lines you read and the change does not alter is left out without a word, and so is a place whose lines are not shown: the screen lists every reached place beside your answer.
- Give each "impact" and "risk" sentence three short parts, each from the lines you read: "now" (what the place does today), "then" (what it does once the change is in), "todo" (the one thing to do there: what to change, or what to check and how). Leave a part empty when the lines do not show it; do not guess.
- Leave out problems the code already has and the change does not touch. Never say what you could not check; leave it out.
- Do not assign grades (the system computes them). At most 24 sentences.
- Give each sentence except "summary" and "people" an "area": the short business name (two to four words, in the answer language, no code identifiers or file names) of the screen, feature, report or data the sentence is about, such as "order screen", "sales report", "refund records". Sentences about the same place share the same area, spelled the same. An area names a place, never a kind of finding ("precedent", "extra check", "risk"): a precedent sentence takes the area of the place that holds the precedent.
- Give each sentence a "headline": the sentence shortened to what a reader scans first, at most about 25 characters in Korean (6 words in English), in business words with no code identifiers, file names or backticks. A "decide" headline is the open question itself ("포인트도 잔액을 따로 둘까?"); others name the fact ("결제수단 목록에 포인트 추가"). The headline adds nothing the text does not say; the text stays complete.
{language}
Output JSON: {"answer":[{"section":"summary|decide|impact|risk|test|people","area":"…","headline":"…","text":"…","now":"…","then":"…","todo":"…","evidenceIds":["E1"]}]}`

// Answer answers question on graph g through L7 (egress: consent, redaction,
// budget), keeping only the sentences that pass the citation check, like
// Summarize. history is the conversation so far, oldest first. The answer is
// in the question's language (outlang.OfQuestion), else screen's. planned
// says no branch or pull request is attached: the starting points are the
// code the question names, and the change is not made yet.
func Answer(ctx context.Context, db *sql.DB, client *egress.Client, g Graph, question string, history []Exchange, planned bool, screen outlang.Lang) Summary {
	return AnswerWith(ctx, db, client, g, question, history, planned, screen, Values{})
}

// Values is code naming the values of a column the question's flow keeps a
// lookup table of (결제수단우선순위 → 수금상세.결제수단): a change adding a
// value reaches it though no import or call leads there (ask.Reach). Kinds[i]
// says what Code[i] is: "" naming the values, ValuePrecedent code of Sibling
// (a value of the same column kept apart: its tables and branches),
// ValueRegistry code listing table names (the access log, the destruction
// registry).
type Values struct {
	// Literal is the number the question changes when Code holds it (Kinds ValueLiteral).
	Literal string
	Column  string
	Table   string
	Sibling string
	Code    []evidence.Evidence
	Kinds   []string
	// Said is code saying the question's words that nothing leads to
	// (impactask.Said): candidates the answer reads before it names any.
	Said []evidence.Evidence
}

// Kinds of Values.Code besides code naming the values (ask.ValuePrecedent, ask.ValueRegistry).
const (
	ValuePrecedent = "precedent"
	ValueRegistry  = "registry"
	ValueLiteral   = "literal"
)

// AnswerWith is Answer with the value places added to the evidence.
func AnswerWith(ctx context.Context, db *sql.DB, client *egress.Client, g Graph, question string, history []Exchange, planned bool, screen outlang.Lang, vals Values) Summary {
	lang := outlang.OfQuestion(question, screen)
	p := pack(g, lang)
	p.asked = question
	labels := map[string]string{}
	for _, list := range [][]Node{g.Seeds, g.Nodes, g.Parts, sideNodes(g)} {
		for _, n := range list {
			labels[n.ID] = n.Source + "/" + nodeName(n)
		}
	}
	for i, c := range g.Coupled {
		labels[fmt.Sprintf("C%d", i+1)] = c.Source + "/" + c.Path
	}
	for i, pol := range g.Policies {
		labels[fmt.Sprintf("P%d", i+1)] = pol.Title
	}
	for i, n := range g.Tests.Files {
		if i >= 15 {
			break
		}
		p.add(n.ID, nodeEvidence(n, lang.Pick("[test] ", "[테스트] ")+nodeLabel(n, lang), true))
		labels[n.ID] = n.Source + "/" + nodeName(n)
	}
	for i, id := range g.Tests.Untested {
		if i >= 10 {
			break
		}
		ref := fmt.Sprintf("U%d", i+1)
		p.add(ref, evidence.Evidence{Kind: evidence.KindMetric, Quote: lang.Pick("[no test reaches] ", "[닿는 테스트 없음] ") + labels[id]})
		labels[ref] = labels[id] // a seed
	}
	for i, person := range g.AskPeople {
		if i >= 5 {
			break
		}
		q := fmt.Sprintf(lang.Pick("[owner · %d affected files · share %.0f%% · %s] %s", "[담당 · 영향 파일 %d개 · 지분 %.0f%% · %s] %s"), person.Files, person.Share*100, person.Window, person.DisplayName)
		ref := fmt.Sprintf("O%d", i+1)
		p.add(ref, evidence.Evidence{Kind: evidence.KindMetric, Quote: q})
		labels[ref] = person.DisplayName
	}
	var b strings.Builder
	spans := addCode(ctx, db, p, g)
	b.WriteString(addPatch(p, labels, spans, g.Diff, lang))
	readers, err := addReaders(ctx, db, p, labels, spans, g, lang)
	if err != nil {
		log.Printf("impact: %v", err) // the graph still answers
	}
	b.WriteString(readers)
	b.WriteString(addValues(p, labels, vals, lang))
	b.WriteString(addSaid(p, labels, vals.Said, lang))
	b.WriteString(addForks(p, g.Forks, lang))
	b.WriteString(sharedNote(p, g.SharedUses, lang))
	for _, x := range history {
		fmt.Fprintf(&b, lang.Pick("Earlier question: %s\n", "앞선 질문: %s\n"), x.Question)
		for _, line := range x.Answer {
			fmt.Fprintf(&b, lang.Pick("Earlier answer: %s\n", "앞선 답: %s\n"), line)
		}
	}
	if planned {
		b.WriteString(lang.Pick("The change is only planned: no branch or pull request is attached, and the starting points are the code the question names.\n", "이 변경은 아직 계획일 뿐이다: 붙인 브랜치·PR 이 없고, 시작점은 질문이 가리킨 코드다.\n"))
	}
	fmt.Fprintf(&b, lang.Pick("Question: %s\n\n", "질문: %s\n\n"), question)
	s := complete(ctx, db, client, p, lang.Fill(answerSystem), b.String(), "answer")
	if len(s.Items) > 0 {
		s.Labels, s.Spans = map[string]string{}, spans
		names := nodeNames(g)
		for i, it := range s.Items {
			s.Items[i].Text = nameIDs(it.Text, names)
			if c := it.Change; c != nil {
				c.Now, c.Then, c.Todo = nameIDs(c.Now, names), nameIDs(c.Then, names), nameIDs(c.Todo, names)
			}
			for _, n := range it.Nodes {
				s.Labels[n] = labels[n]
			}
		}
	}
	return s
}

// addValues puts the value places in the pack and labels ("V1" → path), and
// says in the prompt which refs they are, by kind: no edge of the graph leads
// there.
func addValues(p *l7Pack, labels map[string]string, vals Values, lang outlang.Lang) string {
	refs := map[string][]string{}
	for i, ev := range vals.Code {
		node := fmt.Sprintf("V%d", i+1)
		ref := p.pack.Add(ev)
		p.nodeOf[ref] = node
		labels[node] = ev.Locator.Repo + "/" + ev.Locator.Path
		kind := ""
		if i < len(vals.Kinds) {
			kind = vals.Kinds[i]
		}
		refs[kind] = append(refs[kind], ref)
	}
	if len(vals.Code) == 0 {
		return ""
	}
	var b strings.Builder
	if r := refs[""]; len(r) > 0 {
		table, column, ok := strings.Cut(vals.Column, ".")
		if !ok {
			table, column = "", vals.Column
		}
		fmt.Fprintf(&b, lang.Pick("Code naming the values of column %s of table %s (the values %s lists; no import or call leads there, the same values do): %s. A change adding a value reaches each of them: give each an \"impact\" or \"risk\" sentence.\n",
			"%[2]s 표 %[1]s 칼럼의 값을 쓰는 코드(%[3]s 가 나열하는 값; import·호출이 아니라 같은 값으로 이어짐): %[4]s. 값을 하나 더하는 변경은 이곳마다 닿는다: 각각 \"impact\" 나 \"risk\" 문장으로 쓴다.\n"),
			column, table, vals.Table, strings.Join(r, ", "))
	}
	if r := refs[ValuePrecedent]; len(r) > 0 {
		fmt.Fprintf(&b, lang.Pick("Code of %s, a value of the same column kept apart with tables and branches of its own (a precedent): %s. A new value of the same kind (with a balance or history of its own) may need the like: say so in a \"risk\" sentence.\n",
			"같은 칼럼의 값 %s 를 따로 다루는 코드(자기 표·전용 분기를 가진 선례): %s. 새 값이 잔액·이력 같은 자기 데이터를 가지면 이와 같은 표·분기가 필요할 수 있다: \"risk\" 문장으로 쓴다.\n"),
			vals.Sibling, strings.Join(r, ", "))
	}
	if r := refs[ValueRegistry]; len(r) > 0 {
		fmt.Fprintf(&b, lang.Pick("Code listing table names as data (no import or query leads there, the names do): %s. A new table must be added there too: say so in a \"risk\" sentence.\n",
			"표 이름을 데이터로 나열하는 코드(import·쿼리가 아니라 이름으로 이어짐): %s. 새 표를 만들면 여기에도 등록해야 한다: \"risk\" 문장으로 쓴다.\n"),
			strings.Join(r, ", "))
	}
	if r := refs[ValueLiteral]; len(r) > 0 {
		fmt.Fprintf(&b, lang.Pick("Code holding the number %s the question changes, beside the words of what it is a number of (no import or call leads there, the same number does): %s. Each must change with it, a generated file be made again, a test's values be checked: give each an \"impact\" sentence.\n",
			"질문이 바꾸는 숫자 %s 를 그 대상의 낱말 옆에 가진 코드(import·호출이 아니라 같은 숫자로 이어짐): %s. 이곳마다 함께 바꾸거나, 생성 파일은 다시 만들고, 테스트 값은 맞는지 봐야 한다: 각각 \"impact\" 문장으로 쓴다.\n"),
			vals.Literal, strings.Join(r, ", "))
	}
	b.WriteString(lang.Pick("In backticks, put only a name exactly as it is in that code, never joined (no table.column).\n",
		"backtick 에는 그 코드에 그대로 있는 이름 하나만 넣는다(표.칼럼처럼 이어 붙이지 않는다).\n"))
	return b.String()
}

// addSaid puts the code saying the question's words in the pack and labels
// ("W1" → path), and says in the prompt that nothing but the words leads there.
func addSaid(p *l7Pack, labels map[string]string, said []evidence.Evidence, lang outlang.Lang) string {
	if len(said) == 0 {
		return ""
	}
	refs := make([]string, len(said))
	for i, ev := range said {
		node := fmt.Sprintf("W%d", i+1)
		refs[i] = p.pack.Add(ev)
		p.nodeOf[refs[i]] = node
		labels[node] = ev.Locator.Repo + "/" + ev.Locator.Path
	}
	return fmt.Sprintf(lang.Pick("Code found only because it says the question's words (no import, call or value leads there): %s. Most of it is unrelated. Read each: name it in an \"impact\" or \"risk\" sentence only when its own lines show it handles the very thing being changed, and say that no call leads there; leave the rest out without a word.\n",
		"질문의 말이 들어 있어서 찾은 코드(import·호출·값으로 이어지지 않음): %s. 대부분은 관련이 없다. 하나씩 읽고, 그 줄이 바꾸려는 바로 그것을 다룬다는 게 보일 때만 \"impact\" 나 \"risk\" 문장으로 쓰고 호출로 이어지지는 않는다고 밝힌다. 나머지는 언급하지 않는다.\n"),
		strings.Join(refs, ", "))
}

// addForks puts the fork candidates (Graph.Forks) in the pack and says in
// the prompt which refs they are, for the "decide" section.
// sharedNote names the refs of the shared functions the changed code calls
// (pack puts them in): what the change feeds them reaches every other
// place that calls them, though no edge of the graph leads there.
func sharedNote(p *l7Pack, uses []SharedUse, lang outlang.Lang) string {
	refOf := map[string]string{}
	for ref, node := range p.nodeOf {
		refOf[node] = ref
	}
	var parts []string
	for _, u := range uses {
		if ref, ok := refOf[u.Node.ID]; ok {
			parts = append(parts, fmt.Sprintf(lang.Pick("%s (%d other places)", "%s (다른 %d곳)"), ref, u.Callers))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf(lang.Pick("Shared functions the changed code also calls: %s. What the change feeds them (a new value, new rows) reaches every place that calls them: give each an \"impact\" or \"risk\" sentence.\n",
		"변경 코드가 함께 부르는 공용 함수: %s. 변경이 넘기는 것(새 값, 새 행)은 이 함수를 부르는 곳마다 닿는다: 각각 \"impact\" 나 \"risk\" 문장으로 쓴다.\n"),
		strings.Join(parts, ", "))
}

func addForks(p *l7Pack, forks []Fork, lang outlang.Lang) string {
	var refs []string
	for _, f := range forks {
		for i, n := range f.Nodes {
			var q string
			switch {
			case f.Kind == ForkRewrite:
				q = fmt.Sprintf(lang.Pick("[fork candidate · rewrites rows of %s the changed code inserts]", "[갈림길 후보 · 변경 코드가 넣는 %s 행을 나중에 고쳐 씀]"), f.Subject)
			case i == 0:
				q = fmt.Sprintf(lang.Pick("[fork candidate · the changed code calls %s: an existing value has a branch of its own]", "[갈림길 후보 · 변경 코드가 %s 를 부름: 기존 값 하나가 따로 가는 분기]"), "`"+f.Subject+"`")
			default:
				q = fmt.Sprintf(lang.Pick("[fork candidate · next to %s, writes a table of that value]", "[갈림길 후보 · %s 옆에서 그 값만의 표에 씀]"), "`"+f.Subject+"`")
			}
			q += " " + nodeLabel(n, lang)
			if n.Via != nil && n.Via.Detail != "" {
				q += " (" + n.Via.Detail + ")"
			}
			static := n.Via != nil && (n.Via.Certainty == "static" || n.Via.Certainty == "scip")
			before := p.pack.Len()
			p.add(n.ID, nodeEvidence(n, q, static))
			refs = append(refs, p.pack.Items()[before].Ref)
		}
	}
	if len(refs) == 0 {
		return ""
	}
	return fmt.Sprintf(lang.Pick("Fork candidates (%s): code that already settles a case of its own — a predicate the changed code calls that singles out one existing value (and that value's own table), or code that later rewrites rows the changed code inserts. When the question adds or changes a value or a case, write each choice to settle before building in \"decide\" (does the new one follow that value's branch and table? do those rewrites apply to its rows?), citing them; leave the choice open. Otherwise write no \"decide\" sentence.\n",
		"갈림길 후보(%s): 이미 한 경우를 따로 정해 둔 코드 — 변경 코드가 부르는 판별 함수가 기존 값 하나를 따로 다루거나(그 값만의 표가 있으면 함께), 변경 코드가 넣는 행을 다른 코드가 나중에 고쳐 쓴다. 질문이 값이나 경우를 더하거나 바꾸면, 만들기 전에 정할 것을 \"decide\" 문장으로 쓴다(새 값도 그 값처럼 따로 분기·표를 두나? 그 고쳐 쓰기가 새 행에도 적용되나?) — 이 후보를 근거로 달고, 답을 정하지 말고 열어 둔다. 아니면 \"decide\" 문장을 쓰지 않는다.\n"),
		strings.Join(refs, ", "))
}

// internalID is a graph node id as a word ("s399", "f40").
var internalID = regexp.MustCompile(`\b[a-z]\d+\b`)

// nameIDs puts the code name in place of a node id the model still wrote
// (a person reads names, never "s399").
func nameIDs(text string, names idNames) string {
	return internalID.ReplaceAllStringFunc(text, func(id string) string {
		if name, ok := names[id]; ok {
			return "`" + name + "`"
		}
		return id
	})
}

// nodeName is a node's symbol ("path#name") or, for a file, its path.
func nodeName(n Node) string {
	if n.Symbol != "" {
		return n.Symbol
	}
	return n.Path
}

// headlineMax bounds a sentence's short version: a card line, never a paragraph.
const headlineMax = 48

// headlineLabel trims the model's headline to a card line, or "" when there
// is none or it is too long (the screen then cuts the text itself). Backticks
// go: the headline names places in words.
func headlineLabel(s string) string {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "`", "")), " ")
	if s == "" || utf8.RuneCountInString(s) > headlineMax {
		return ""
	}
	return s
}

// areaMax bounds an answer-map label: a few words, never a sentence.
const areaMax = 24

// areaLabel trims the model's area to a short label, or "" when it is not one
// (too long, or a path or code name the contract forbids).
func areaLabel(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > areaMax || strings.ContainsAny(s, "/`#()") {
		return ""
	}
	return s
}
