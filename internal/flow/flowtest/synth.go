package flowtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 큰 작업 공간 합성(QA-21): 운영 작업 공간 크기(영역 22개, 영역 없는 컴포넌트 약 150개,
// 파일 1945개짜리 crm 저장소, 저장소 여러 개)의 git 저장소들을 디스크에 쓴다.
// 제품 지도(GET /map?level=product) 성능 시험이 실제 수집·추출·묶기를 거쳐 읽는다.

// SynthDomains are the business folders of the synthetic repositories; each
// becomes one area.
var SynthDomains = []string{
	"payment", "reservation", "customer", "cart", "shipping", "inventory", "billing", "insurance",
	"staff", "schedule", "notice", "message", "coupon", "membership", "report", "settlement",
	"survey", "consent", "document", "device", "branch", "marketing",
}

// SynthShared is how many shared widget folders the crm screen repository
// holds (components without an area).
const SynthShared = 149

// SynthSize says how big the synthetic workspace is.
type SynthSize struct {
	Screens    int // screens per domain in crm
	Buttons    int // buttons (each a journey) per screen
	SharedEach int // files per shared widget folder
	Files      int // crm topped up to this many files (0 = no top up)
}

// SynthProd is about the production workspace size: crm holds 1945 files.
var SynthProd = SynthSize{Screens: 30, Buttons: 3, SharedEach: 8, Files: 1945}

// WriteSynth writes the repositories crm (vue screens), api (fastify +
// drizzle), admin (vue) and utils under dir, one folder each, and returns
// their paths. The caller commits them (git init · add · commit).
func WriteSynth(dir string, size SynthSize) (map[string]string, error) {
	repos := map[string]map[string]string{
		"crm":   crmFiles(size),
		"api":   apiFiles(),
		"admin": adminFiles(),
		"utils": utilsFiles(),
	}
	out := map[string]string{}
	for name, files := range repos {
		root := filepath.Join(dir, name)
		for p, text := range files {
			full := filepath.Join(root, p)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
				return nil, err
			}
		}
		out[name] = root
	}
	return out, nil
}

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func crmFiles(size SynthSize) map[string]string {
	f := map[string]string{
		"package.json":  `{"name": "crm", "dependencies": {"vue": "^3", "vue-router": "^4", "axios": "^1"}}`,
		"tsconfig.json": `{"compilerOptions": {"baseUrl": "."}}`,
		"src/main.ts":   "import router from './router'\nrouter.isReady()\n",
	}
	var imports, routes strings.Builder
	for di, d := range SynthDomains {
		var api strings.Builder
		api.WriteString("import axios from 'axios'\n")
		for i := 0; i < size.Buttons+1; i++ {
			fmt.Fprintf(&api, "export const %s%d = (id: string) => axios.post(`/v1/%s/act%d/${id}`)\n", d, i, d, i)
		}
		fmt.Fprintf(&api, "export const load%s = (id: string) => axios.get(`/v1/%s/${id}`)\n", title(d), d)
		f["src/api/"+d+".ts"] = api.String()
		f["src/composables/"+d+"/use"+title(d)+".ts"] = fmt.Sprintf("import { load%s } from '../../api/%s'\nexport function use%s(id: string) {\n  return load%s(id)\n}\n", title(d), d, title(d), title(d))
		for s := 0; s < size.Screens; s++ {
			name := fmt.Sprintf("%s%dPage", title(d), s)
			var b strings.Builder
			b.WriteString("<template>\n  <div>\n")
			for i := 0; i < size.Buttons; i++ {
				fmt.Fprintf(&b, "    <button @click=\"onAct%d\">%s %d</button>\n", i, d, i)
			}
			drawn := screenWidgets(di*size.Screens + s)
			for _, w := range drawn {
				fmt.Fprintf(&b, "    <%s />\n", widgetName(w, 0))
			}
			b.WriteString("  </div>\n</template>\n<script setup lang=\"ts\">\nimport { onMounted } from 'vue'\n")
			for _, w := range drawn {
				fmt.Fprintf(&b, "import %s from '../../widgets/widget%03d/%s.vue'\n", widgetName(w, 0), w, widgetName(w, 0))
			}
			fmt.Fprintf(&b, "import { %s } from '../../api/%s'\n", synthAPIList(d, size.Buttons), d)
			fmt.Fprintf(&b, "import { use%s } from '../../composables/%s/use%s'\n", title(d), d, title(d))
			b.WriteString("const props = defineProps(['id'])\n")
			for i := 0; i < size.Buttons; i++ {
				fmt.Fprintf(&b, "async function onAct%d() {\n  await %s%d(props.id)\n}\n", i, d, i)
			}
			fmt.Fprintf(&b, "async function onLoad() {\n  await load%s(props.id)\n}\nonMounted(() => { onLoad(); use%s(props.id) })\n</script>\n", title(d), title(d))
			f[fmt.Sprintf("src/views/%s/%s.vue", d, name)] = b.String()
			fmt.Fprintf(&imports, "import %s from './views/%s/%s.vue'\n", name, d, name)
			fmt.Fprintf(&routes, "  { path: '/%s/%d', component: %s },\n", d, s, name)
		}
	}
	f["src/router.ts"] = "import { createRouter } from 'vue-router'\n" + imports.String() +
		"export default createRouter({ routes: [\n" + routes.String() + "] })\n"
	for w := 0; w < SynthShared; w++ {
		dir := fmt.Sprintf("src/widgets/widget%03d/", w)
		for k := 0; k < size.SharedEach; k++ {
			f[dir+widgetName(w, k)+".vue"] = widgetVue(w, k, size.SharedEach)
		}
	}
	for k := 0; size.Files > 0 && len(f) < size.Files; k++ { // top up to the file count, one widget at a time
		f[fmt.Sprintf("src/widgets/widget%03d/extra%d.ts", k%SynthShared, k)] = fmt.Sprintf("export const extra%d = %d\n", k, k)
	}
	return f
}

// screenWidgets are the shared widgets screen n draws (spread over all of them).
func screenWidgets(n int) []int {
	return []int{n % SynthShared, (n*7 + 3) % SynthShared, (n*13 + 5) % SynthShared, (n*31 + 11) % SynthShared}
}

func widgetName(w, k int) string { return fmt.Sprintf("W%03dP%d", w, k) }

// widgetVue is part k of shared widget w: it draws its next part, and part 0
// also draws the next widget, so the template tree is deep and wide like a
// real screen repository's.
func widgetVue(w, k, parts int) string {
	var children []string
	if k+1 < parts {
		children = append(children, fmt.Sprintf("./%s.vue", widgetName(w, k+1)))
	}
	if k == 0 {
		next := (w + 1) % SynthShared
		children = append(children, fmt.Sprintf("../widget%03d/%s.vue", next, widgetName(next, 0)))
	}
	var tpl, imp strings.Builder
	for _, c := range children {
		name := strings.TrimSuffix(c[strings.LastIndex(c, "/")+1:], ".vue")
		fmt.Fprintf(&tpl, "    <%s />\n", name)
		fmt.Fprintf(&imp, "import %s from '%s'\n", name, c)
	}
	return fmt.Sprintf("<template>\n  <div>\n    <span>{{ label }}</span>\n%s  </div>\n</template>\n<script setup lang=\"ts\">\n%s"+
		"const label = 'w%d-%d'\nfunction format(x: number) {\n  return x + %d\n}\n</script>\n", tpl.String(), imp.String(), w, k, k)
}

func synthAPIList(d string, buttons int) string {
	var names []string
	for i := 0; i < buttons; i++ {
		names = append(names, fmt.Sprintf("%s%d", d, i))
	}
	return strings.Join(append(names, "load"+title(d)), ", ")
}

func apiFiles() map[string]string {
	f := map[string]string{
		"package.json":  `{"name": "api", "dependencies": {"fastify": "^4", "drizzle-orm": "^0.4"}}`,
		"tsconfig.json": `{"compilerOptions": {"baseUrl": "."}}`,
	}
	var app strings.Builder
	app.WriteString("import Fastify from 'fastify'\n")
	for _, d := range SynthDomains {
		fmt.Fprintf(&app, "import %s from './modules/%s/routes'\n", d, d)
	}
	app.WriteString("const app = Fastify()\n")
	for _, d := range SynthDomains {
		fmt.Fprintf(&app, "app.register(%s)\n", d)
		dir := "src/modules/" + d + "/"
		var r strings.Builder
		fmt.Fprintf(&r, "import { list, act } from './service'\nexport default async function routes(fastify: any) {\n")
		fmt.Fprintf(&r, "  fastify.get('/v1/%s/:id', async (req: any) => list(req.params.id))\n", d)
		for i := 0; i < 4; i++ {
			fmt.Fprintf(&r, "  fastify.post('/v1/%s/act%d/:id', async (req: any) => act(req.params.id))\n", d, i)
		}
		r.WriteString("}\n")
		f[dir+"routes.ts"] = r.String()
		f[dir+"service.ts"] = fmt.Sprintf("import { db } from '../../db'\nimport { %ss } from './schema'\n"+
			"export function list(id: string) {\n  return db.select().from(%ss)\n}\nexport function act(id: string) {\n  return db.insert(%ss).values({ id })\n}\n", d, d, d)
		f[dir+"schema.ts"] = fmt.Sprintf("import { pgTable, serial } from 'drizzle-orm/pg-core'\nexport const %ss = pgTable('%ss', {\n  id: serial('id'),\n})\n", d, d)
	}
	f["src/app.ts"] = app.String()
	f["src/db.ts"] = "export const db: any = {}\n"
	return f
}

func adminFiles() map[string]string {
	f := map[string]string{
		"package.json": `{"name": "admin", "dependencies": {"vue": "^3", "axios": "^1"}}`,
	}
	for _, d := range SynthDomains[:6] {
		f["src/pages/"+d+"/Admin"+title(d)+".vue"] = fmt.Sprintf("<template><button @click=\"onSave\">save</button></template>\n<script setup lang=\"ts\">\n"+
			"import axios from 'axios'\nasync function onSave() {\n  await axios.get('/v1/%s/1')\n}\n</script>\n", d)
	}
	return f
}

func utilsFiles() map[string]string {
	f := map[string]string{"package.json": `{"name": "@acme/utils"}`}
	for i := 0; i < 20; i++ {
		f[fmt.Sprintf("src/fmt/f%d.ts", i)] = fmt.Sprintf("export const f%d = (x: number) => x * %d\n", i, i)
	}
	return f
}
