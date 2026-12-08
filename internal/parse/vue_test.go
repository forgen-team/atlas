package parse

import (
	"strings"
	"testing"
)

const vueSample = `<template>
  <div>
    <template v-slot:a><span>{{ x }}</span></template>
    <!-- <script>bogus()</script> -->
  </div>
</template>

<script lang="ts">
export default { name: 'A' }
</script>
<!-- <script setup>commented()</script> -->
<script setup lang="ts">
import { ref } from 'vue'
const count = ref(0)
</script>
<style scoped>
.a { content: "</script>"; }
</style>
<script src="./external.js" />
`

func TestVueScripts(t *testing.T) {
	blocks := VueScripts([]byte(vueSample))
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks: %+v", len(blocks), blocks)
	}
	a, b := blocks[0], blocks[1]
	if a.Lang != TS || a.Setup || a.LineOffset != 7 || strings.TrimSpace(string(a.Src)) != "export default { name: 'A' }" {
		t.Errorf("script: %+v %q", a, a.Src)
	}
	if !b.Setup || b.Lang != TS || b.LineOffset != 11 {
		t.Errorf("script setup: %+v", b)
	}
	if got := vueSample[b.ByteOffset : int(b.ByteOffset)+len(b.Src)]; got != string(b.Src) {
		t.Errorf("ByteOffset does not map back: %q", got)
	}

	tr := mustParse(t, newTestPool(t, 1), b.Lang, string(b.Src))
	decl := find(t, tr, "lexical_declaration")
	n := tr.Nodes[decl]
	if row := n.StartRow + b.LineOffset; row != 13 {
		t.Errorf("const count row in SFC = %d, want 13", row)
	}
	start := n.Start + b.ByteOffset
	if !strings.HasPrefix(vueSample[start:], "const count = ref(0)") {
		t.Errorf("byte offset maps to %q", vueSample[start:start+20])
	}
}

func TestVueScriptsLang(t *testing.T) {
	cases := map[string]Lang{
		"<script>x</script>":               TSX,
		"<script lang='js'>x</script>":     TSX,
		"<script lang=\"tsx\">x</script>":  TSX,
		"<SCRIPT LANG=\"TS\">x</SCRIPT>":   TS,
		"<script setup lang=ts>x</script>": TS,
	}
	for src, want := range cases {
		bs := VueScripts([]byte(src))
		if len(bs) != 1 || bs[0].Lang != want || string(bs[0].Src) != "x" {
			t.Errorf("%s: %+v", src, bs)
		}
	}
	if bs := VueScripts([]byte("<script setup>\nlet a")); len(bs) != 1 || !bs[0].Setup || string(bs[0].Src) != "\nlet a" {
		t.Errorf("unterminated: %+v", bs)
	}
	if bs := VueScripts([]byte("<template><p>no script</p></template>")); bs != nil {
		t.Errorf("template only: %+v", bs)
	}
}
