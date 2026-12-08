// atlas parser PoC — WASM side helper.
//
// The tree is walked inside the module and flattened into one buffer of
// (symbol|flags, start_byte, end_byte) triples, so Go crosses the wasm
// boundary once per file instead of once per node.
#include <stdint.h>
#include <stdlib.h>
#include "tree_sitter/api.h"

const TSLanguage *tree_sitter_typescript(void);
const TSLanguage *tree_sitter_tsx(void);

static TSParser *parsers[2];
static uint32_t *buf;
static uint32_t cap; // in nodes

static const TSLanguage *lang_of(int lang) {
  return lang == 1 ? tree_sitter_tsx() : tree_sitter_typescript();
}

__attribute__((export_name("atlas_alloc"))) void *atlas_alloc(uint32_t n) { return malloc(n); }
__attribute__((export_name("atlas_free"))) void atlas_free(void *p) { free(p); }
__attribute__((export_name("atlas_buf"))) uint32_t *atlas_buf(void) { return buf; }

__attribute__((export_name("atlas_symbol_count"))) uint32_t atlas_symbol_count(int lang) {
  return ts_language_symbol_count(lang_of(lang));
}

__attribute__((export_name("atlas_symbol_name"))) const char *atlas_symbol_name(int lang, uint32_t sym) {
  return ts_language_symbol_name(lang_of(lang), (TSSymbol)sym);
}

static int push(uint32_t n, uint32_t a, uint32_t b, uint32_t c) {
  if (n >= cap) {
    uint32_t ncap = cap ? cap * 2 : 65536;
    uint32_t *nb = realloc(buf, (size_t)ncap * 3 * sizeof(uint32_t));
    if (!nb) return 0;
    buf = nb;
    cap = ncap;
  }
  buf[n * 3] = a;
  buf[n * 3 + 1] = b;
  buf[n * 3 + 2] = c;
  return 1;
}

// Returns the node count, or 0xFFFFFFFF on failure. Records live in atlas_buf().
__attribute__((export_name("atlas_parse"))) uint32_t atlas_parse(int lang, const char *src, uint32_t len) {
  TSParser *p = parsers[lang];
  if (!p) {
    p = ts_parser_new();
    ts_parser_set_language(p, lang_of(lang));
    parsers[lang] = p;
  }
  TSTree *t = ts_parser_parse_string(p, NULL, src, len);
  if (!t) return 0xFFFFFFFFu;
  TSTreeCursor c = ts_tree_cursor_new(ts_tree_root_node(t));
  uint32_t n = 0;
  for (;;) {
    TSNode node = ts_tree_cursor_current_node(&c);
    uint32_t head = (uint32_t)ts_node_symbol(node) | ((uint32_t)ts_node_is_error(node) << 16) |
                    ((uint32_t)ts_node_is_missing(node) << 17);
    if (!push(n, head, ts_node_start_byte(node), ts_node_end_byte(node))) {
      n = 0xFFFFFFFFu;
      break;
    }
    n++;
    if (ts_tree_cursor_goto_first_child(&c)) continue;
    while (!ts_tree_cursor_goto_next_sibling(&c)) {
      if (!ts_tree_cursor_goto_parent(&c)) goto done;
    }
  }
done:
  ts_tree_cursor_delete(&c);
  ts_tree_delete(t);
  return n;
}
