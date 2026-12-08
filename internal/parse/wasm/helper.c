// atlas parser — WASM side helper (built by scripts/build-grammars.sh).
//
// The tree is walked inside the module and flattened into one buffer of
// fixed-size records in pre-order, so Go crosses the wasm boundary once per
// file instead of once per node. Record layout (ATLAS_REC uint32 words):
//
//   [0] symbol (low 16 bits) | flags << 16 (named, error, missing, extra)
//   [1] field id (0 = none)
//   [2] start byte   [3] end byte
//   [4] start row    [5] end row
//   [6] parent record index (0xFFFFFFFF for the root)
#include <stdint.h>
#include <stdlib.h>
#include "tree_sitter/api.h"

#define ATLAS_REC 7
#define NO_PARENT 0xFFFFFFFFu

const TSLanguage *tree_sitter_typescript(void);
const TSLanguage *tree_sitter_tsx(void);

static TSParser *parsers[2];
static uint32_t *buf;
static uint32_t cap;    // in records
static uint32_t *stack; // record index of each ancestor on the cursor path
static uint32_t stack_cap;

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

// Field ids run 1..count; 0 means "no field".
__attribute__((export_name("atlas_field_count"))) uint32_t atlas_field_count(int lang) {
  return ts_language_field_count(lang_of(lang));
}

__attribute__((export_name("atlas_field_name"))) const char *atlas_field_name(int lang, uint32_t id) {
  return ts_language_field_name_for_id(lang_of(lang), (TSFieldId)id);
}

static int grow(uint32_t **p, uint32_t *c, uint32_t need, uint32_t words) {
  if (need < *c) return 1;
  uint32_t nc = *c ? *c * 2 : 65536;
  uint32_t *np = realloc(*p, (size_t)nc * words * sizeof(uint32_t));
  if (!np) return 0;
  *p = np;
  *c = nc;
  return 1;
}

static int push(uint32_t n, TSNode node, TSFieldId field, uint32_t parent) {
  if (!grow(&buf, &cap, n, ATLAS_REC)) return 0;
  uint32_t flags = (uint32_t)ts_node_is_named(node) | ((uint32_t)ts_node_is_error(node) << 1) |
                   ((uint32_t)ts_node_is_missing(node) << 2) | ((uint32_t)ts_node_is_extra(node) << 3);
  uint32_t *r = buf + (size_t)n * ATLAS_REC;
  r[0] = (uint32_t)ts_node_symbol(node) | (flags << 16);
  r[1] = field;
  r[2] = ts_node_start_byte(node);
  r[3] = ts_node_end_byte(node);
  r[4] = ts_node_start_point(node).row;
  r[5] = ts_node_end_point(node).row;
  r[6] = parent;
  return 1;
}

static uint32_t flatten(TSTree *t) {
  TSTreeCursor c = ts_tree_cursor_new(ts_tree_root_node(t));
  uint32_t n = 0, depth = 0;
  for (;;) {
    uint32_t parent = depth ? stack[depth - 1] : NO_PARENT;
    if (!push(n, ts_tree_cursor_current_node(&c), ts_tree_cursor_current_field_id(&c), parent)) {
      n = NO_PARENT;
      break;
    }
    if (ts_tree_cursor_goto_first_child(&c)) {
      if (!grow(&stack, &stack_cap, depth, 1)) {
        n = NO_PARENT;
        break;
      }
      stack[depth++] = n++;
      continue;
    }
    n++;
    while (!ts_tree_cursor_goto_next_sibling(&c)) {
      if (!ts_tree_cursor_goto_parent(&c)) goto done;
      depth--;
    }
  }
done:
  ts_tree_cursor_delete(&c);
  return n;
}

// Returns the record count, or 0xFFFFFFFF on failure. Records live in atlas_buf().
__attribute__((export_name("atlas_parse"))) uint32_t atlas_parse(int lang, const char *src, uint32_t len) {
  TSParser *p = parsers[lang];
  if (!p) {
    p = ts_parser_new();
    if (!ts_parser_set_language(p, lang_of(lang))) return NO_PARENT;
    parsers[lang] = p;
  }
  TSTree *t = ts_parser_parse_string(p, NULL, src, len);
  if (!t) return NO_PARENT;
  uint32_t n = flatten(t);
  ts_tree_delete(t);
  return n;
}
