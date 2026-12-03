#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Generates internal/engines/vllm_catalog.go from vLLM's own published docs.

Run this by hand when bumping the vLLM version this project's catalog is
pinned to (see that file's own header comment for the current pin), or to
regenerate after a hand-edit was lost. It is NOT a go:generate step: the
output is meant to be hand-reviewed and hand-edited before it is committed,
and a generate re-run would silently clobber those edits.

Source: vLLM publishes a sphinx-generated docs page listing every EngineArgs
and AsyncEngineArgs CLI flag (grouped by the underlying dataclass: ModelConfig,
ParallelConfig, CacheConfig, and so on), built directly from its own argparse
metadata - for example https://docs.vllm.ai/en/latest/configuration/engine_args/
for whatever vLLM calls "latest" right now; pin a real release by saving that
version's rendered page locally and passing it as --source instead, since
docs.vllm.ai does not guarantee old-version URLs stay live.

What this script does NOT do: it does not install vLLM, does not run
"vllm serve --help", and does not invent a numeric range or a cross-field rule
that is not already independently confirmed (see KNOWN_CONSTRAINTS below) -
the docs are trusted for a flag's existence, name and rough shape, not for
confirmation that Sparky has actually launched it.

Usage:
    python3 -I scripts/gen_vllm_catalog.py \\
        --source https://docs.vllm.ai/en/latest/configuration/engine_args/ \\
        --vllm-version v0.34.0 \\
        --out internal/engines/vllm_catalog.go

--source accepts a URL or a local HTML file path.

After running, review the output before committing it:
  - skim every entry with HasNoneChoice: true for whether "None" really means
    "leave unset", not a real string value
  - skim every entry with a NegationFlag for whether the second alias really is
    a negation partner (vLLM's BooleanOptionalAction), not a short flag that
    happened to come after a long one
  - skim any Help string that reads oddly after whitespace/tag flattening or
    the automatic length cap (MAX_HELP_LEN) and trim it by hand if it still
    does not read well
  - confirm the 12 pre-existing hand-confirmed keys (tensor_parallel_size,
    gpu_memory_utilization, dtype, quantization, max_model_len,
    served_model_name, kv_cache_dtype, max_num_batched_tokens, max_num_seqs,
    enable_chunked_prefill, enable_auto_tool_choice, tool_call_parser) are
    present with the expected Flag/Type - internal/engines/vllm_catalog_test.go
    has a regression table that checks this mechanically too
  - confirm no numeric constraint appears beyond the ones in KNOWN_CONSTRAINTS
    below, unless you are adding one with your own independent confirmation
"""
import argparse
import datetime
import html as html_module
import re
import subprocess
import sys
import unicodedata
import urllib.request
from html.parser import HTMLParser

# Flags defined on the EngineArgs docs page that are not real engine_params
# keys at all - Sparky resolves and sets these itself from fields the profile
# already has (ModelRef -> local path), never from a free-form flag value.
EXCLUDED_FLAGS = {"--model"}

# The two pre-existing, real-production-launch-confirmed keys that are part
# of vLLM's OpenAI-compatible server CLI (tool-calling behavior), not the
# EngineArgs/AsyncEngineArgs dataclasses this script scrapes - so they never
# appear on the engine_args docs page at all. This is a narrow, deliberate
# exception to the "server-layer flags are out of scope" boundary: unlike
# --api-key/--ssl-*/--allowed-origins (security/process concerns), these two
# are model-serving-behavior flags Sparky already supports today with real
# launch-log confirmation (PLANNING.md's 2026-08-19 Decisions Log entry), so
# they are carried forward by hand rather than dropped or re-scraped from a
# second page with its own markup to learn.
SUPPLEMENTARY_ENTRIES = [
    {
        "key": "enable_auto_tool_choice",
        "flag": "--enable-auto-tool-choice",
        "group": "ToolCalling (vllm serve, not EngineArgs)",
        "type": "FieldBool",
        "help": "Enable auto tool choice for supported models. Required for tool_call_parser to take effect.",
        "negation_flag": "",
        "default": "False",
    },
    {
        "key": "tool_call_parser",
        "flag": "--tool-call-parser",
        "group": "ToolCalling (vllm serve, not EngineArgs)",
        "type": "FieldString",
        "help": "Select the tool call parser depending on the model that you are using, to extract tool calls from the model's output. Requires --enable-auto-tool-choice.",
        "default": "",
    },
]

# Numeric constraints applied as a post-scrape override - never mined from
# docs prose, which is not reliably parseable as a real bound. Add an entry
# here only on independent confirmation (a real launch log, or vLLM's own
# source code asserting it), not a guess. These four are the ones already
# confirmed this way - see PLANNING.md's 2026-08-17 and 2026-08-19 Decisions
# Log entries.
# gpu_memory_utilization is deliberately absent here: its real confirmed
# bound is exclusive at the low end ("> 0", not ">= 0") and inclusive at the
# high end ("<= 1") - an asymmetric shape CatalogEntry's MinInclusive/
# MaxInclusive cannot express. That exact check is instead a named special
# case in internal/engines/vllm.go's ValidateParams, next to the
# tool_call_parser/enable_auto_tool_choice coupling - both are
# Sparky-specific rules the catalog's generic per-field check cannot carry.
KNOWN_CONSTRAINTS = {
    "tensor_parallel_size": (1, None),
    "max_model_len": (1, None),
    "max_num_batched_tokens": (1, None),
    "max_num_seqs": (1, None),
}

# Post-classification overrides for the pre-existing, real-production-launch-
# confirmed keys, applied after the generic scrape/inference pass - never for
# any other key. vLLM's current docs describe these in ways the generic
# heuristic cannot type correctly:
#   - gpu_memory_utilization's docs no longer show one clean Default (several
#     conditional defaults are described in prose instead), and it now has a
#     second long-form alias, --device-memory-utilization, which is a rename
#     for non-GPU installs, not a boolean negation partner - the generic
#     negation-pair check correctly rejects it (the names do not share an
#     enable-/disable-/no- prefix relationship), but with no clean Default the
#     generic pass falls back to FieldString. The real, long-confirmed type is
#     FieldFloat.
#   - max_model_len and max_num_batched_tokens' docs now also accept a
#     human-readable magnitude suffix ("1k", "25.6k") as an alternative to a
#     plain integer - a union shape outside this catalog's scalar ceiling.
#     Sparky's own historical usage, and every existing test, only ever pass a
#     plain integer, so the override keeps the long-confirmed FieldInt shape
#     and replaces the suffix-focused help text with one describing what
#     Sparky's own text field actually accepts.
#   - max_num_seqs has no clean numeric Default in its docs dd (same
#     "mainly for convenience when testing" phrasing as enable_chunked_prefill
#     below), so the generic pass falls back to FieldString; the real,
#     long-confirmed type is FieldInt.
MANUAL_OVERRIDES = {
    "gpu_memory_utilization": {
        "type": "FieldFloat",
        "negation_flag": "",
        "help": "The fraction of GPU memory to use for this instance, from 0 to 1 (for example, 0.9 for 90%). Leave unset to use vLLM's own default.",
    },
    "max_model_len": {
        "type": "FieldInt",
        "help": "Model context length (prompt and output), in tokens. Leave unset to let vLLM derive it from the model config.",
    },
    "max_num_batched_tokens": {
        "type": "FieldInt",
        "help": "Maximum number of tokens that can be processed in a single iteration.",
    },
    "max_num_seqs": {
        "type": "FieldInt",
        "help": "Maximum number of sequences processed in a single iteration.",
    },
}

# ASCII transliteration for the handful of punctuation forms vLLM's docs
# prose actually uses - CLAUDE.md requires ASCII-only in committed files, and
# .claude/hooks/guard.py enforces it. Printed to stderr per substitution so a
# reviewer can see what changed, rather than discovering a guard.py rejection
# with no context later. Built with chr() rather than a literal character, per
# CLAUDE.md's own instruction for this exact situation (a tool writing this
# file would otherwise decode a literal non-ASCII character, or a
# backslash-u escape, back into the real character before saving).
ASCII_SUBSTITUTIONS = {
    chr(0x2018): "'", chr(0x2019): "'",
    chr(0x201C): '"', chr(0x201D): '"',
    chr(0x2013): "-", chr(0x2014): "-",
    chr(0x2026): "...",
    chr(0x00A0): " ",
}

# The pilcrow (paragraph-mark) glyph vLLM's docs theme appends to every
# heading as a "permalink" anchor - stripped from flag names, never a real
# part of one.
PILCROW = chr(0x00B6)

INT_RE = re.compile(r"^-?\d+$")
FLOAT_RE = re.compile(r"^-?\d+\.\d+([eE][-+]?\d+)?$")
WS_RE = re.compile(r"\s+")

# A handful of vLLM's own help strings run past 1000 characters (several
# enum flags spell out a full paragraph per choice). A form's <small> does
# not need the full essay - the <select> itself already lists every choice
# value - so help text is capped here, at a word boundary, rather than left
# for a reviewer to trim by hand one at a time.
MAX_HELP_LEN = 400


def truncate_help(text):
    if len(text) <= MAX_HELP_LEN:
        return text
    cut = text.rfind(" ", 0, MAX_HELP_LEN)
    if cut <= 0:
        cut = MAX_HELP_LEN
    return text[:cut].rstrip(".,;: ") + "..."

# The prefix pairs vLLM's BooleanOptionalAction naming actually uses for a
# flag/negation pair - a plain --no- prefix, or a custom enable-/disable-
# pair. Two long aliases that do not fit one of these (for example
# --gpu-memory-utilization / --device-memory-utilization, which is a rename
# for non-GPU installs, not a boolean) are not a negation pair - the second
# one is discarded, same as a short alias, rather than guessed at.
_NEGATION_PREFIX_PAIRS = (("no-", ""), ("enable-", "disable-"), ("disable-", "enable-"))


def looks_like_negation_pair(name_a, name_b):
    """name_a/name_b are flag names with the leading "--" already removed."""
    for prefix, opposite in _NEGATION_PREFIX_PAIRS:
        if name_a.startswith(prefix) and name_b == opposite + name_a[len(prefix):]:
            return True
        if name_b.startswith(prefix) and name_a == opposite + name_b[len(prefix):]:
            return True
    return False


def sanitize_ascii(text, key):
    out = []
    for ch in text:
        if ord(ch) < 128:
            out.append(ch)
            continue
        replacement = ASCII_SUBSTITUTIONS.get(ch)
        if replacement is None:
            replacement = unicodedata.normalize("NFKD", ch).encode("ascii", "ignore").decode("ascii")
            if replacement == "":
                # No ASCII approximation at all (an arrow, an emoji, ...) -
                # a word-joining character like this is almost always being
                # used as a separator in context, so dropping it outright
                # would glue the surrounding words together.
                replacement = " "
        if replacement != ch:
            print("  [%s] replaced %r with %r" % (key, ch, replacement), file=sys.stderr)
        out.append(replacement)
    return "".join(out)


class FlagBlock:
    """One h4-plus-dl block: a flag's aliases plus its dd children's text."""

    def __init__(self, group):
        self.group = group
        self.aliases = []  # in document order, each a bare "--flag" or "-x"
        self.dd_texts = []  # flattened plain text of each dd, in order


class EngineArgsParser(HTMLParser):
    """Walks the docs page, tracking the current config group from h2/h3
    headers and collecting one FlagBlock per h4-plus-dl pair.
    """

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.blocks = []
        self.group = ""
        self._in_heading_level = None
        self._heading_text = []
        self._in_h4 = False
        self._h4_aliases = []
        self._in_dl = False
        self._in_dd = False
        self._dd_depth = 0
        self._dd_text = []
        self._current_block = None
        self._capture_code_text = False

    def handle_starttag(self, tag, attrs):
        if tag in ("h2", "h3"):
            self._in_heading_level = tag
            self._heading_text = []
        elif tag == "h4":
            self._in_h4 = True
            self._h4_aliases = []
        elif tag == "code" and self._in_h4:
            self._capture_code_text = True
            self._heading_text = []
        elif tag == "dl" and self._current_block is not None:
            self._in_dl = True
        elif tag == "dd" and self._in_dl:
            self._in_dd = True
            self._dd_depth = 0
            self._dd_text = []
        elif self._in_dd:
            self._dd_depth += 1

    def handle_endtag(self, tag):
        if tag in ("h2", "h3") and self._in_heading_level == tag:
            text = "".join(self._heading_text).strip()
            text = text.rstrip(PILCROW).strip()
            if text:
                self.group = text
            self._in_heading_level = None
        elif tag == "code" and self._capture_code_text:
            self._capture_code_text = False
            alias = "".join(self._heading_text).strip()
            if alias:
                self._h4_aliases.append(alias)
            self._heading_text = []
        elif tag == "h4":
            self._in_h4 = False
            if self._h4_aliases:
                self._current_block = FlagBlock(self.group)
                self._current_block.aliases = list(self._h4_aliases)
                self.blocks.append(self._current_block)
        elif tag == "dl":
            self._in_dl = False
            self._current_block = None
        elif tag == "dd" and self._in_dd:
            if self._dd_depth == 0:
                text = WS_RE.sub(" ", "".join(self._dd_text)).strip()
                if self._current_block is not None:
                    self._current_block.dd_texts.append(text)
                self._in_dd = False
            else:
                self._dd_depth -= 1
        elif self._in_dd:
            self._dd_depth -= 1

    def handle_data(self, data):
        if self._in_heading_level is not None or self._capture_code_text:
            self._heading_text.append(data)
        if self._in_dd:
            self._dd_text.append(data)

    def handle_entityref(self, name):
        self.handle_data(html_module.unescape("&" + name + ";"))

    def handle_charref(self, name):
        self.handle_data(html_module.unescape("&#" + name + ";"))


def classify(block):
    """Returns a dict matching one engines.CatalogEntry, or None if this
    block should be excluded (an owned flag, or a shape outside the
    scalar/enum/string-list ceiling this catalog covers).
    """
    flag = block.aliases[0]
    if flag in EXCLUDED_FLAGS:
        return None
    if not flag.startswith("--"):
        # Should not happen - the first alias is always the long form on
        # every block observed - but fail safe rather than emit garbage.
        print("  SKIPPED %r: first alias is not a long flag" % flag, file=sys.stderr)
        return None

    key = flag[2:].replace("-", "_")

    negation_flag = ""
    for alias in block.aliases[1:]:
        if alias.startswith("--") and looks_like_negation_pair(flag[2:], alias[2:]):
            negation_flag = alias
            break
        # a single-dash short alias (-tp, -q, ...), or a second long alias
        # that is not actually a negation pair (a rename, not a toggle),
        # carries no information BuildLaunchSpec needs - Sparky always emits
        # the first long form.

    choices = None
    has_none_choice = False
    default_text = None
    help_parts = []
    for dd in block.dd_texts:
        if dd.startswith("Possible choices:"):
            raw = dd[len("Possible choices:"):].strip()
            choices = [c.strip() for c in raw.split(",") if c.strip()]
            if "None" in choices:
                choices = [c for c in choices if c != "None"]
                has_none_choice = True
        elif dd.startswith("Default:"):
            default_text = dd[len("Default:"):].strip()
        else:
            help_parts.append(dd)
    help_text = " ".join(help_parts).strip()

    if choices is not None:
        return {
            "key": key, "flag": flag, "group": block.group, "type": "FieldEnum",
            "help": help_text, "enum_choices": choices, "has_none_choice": has_none_choice,
            "default": default_text or "",
        }

    if negation_flag or default_text in ("True", "False"):
        return {
            "key": key, "flag": flag, "group": block.group, "type": "FieldBool",
            "help": help_text, "negation_flag": negation_flag,
            "default": default_text or "",
        }

    if default_text is not None and (default_text.startswith("{") or
                                      (default_text.startswith("[") and "comma-separated" not in help_text.lower())):
        print("  EXCLUDED %r: nested/complex default %r is outside this catalog's shape ceiling" % (flag, default_text), file=sys.stderr)
        return None

    # vLLM's docs generator adds this exact note to every dataclass-typed
    # CLI argument (a nested config, e.g. SpeculativeConfig) - a reliable
    # marker even when, unlike --compilation-config above, no literal dict
    # Default is rendered to catch on its own.
    if "valid json string" in help_text.lower():
        print("  EXCLUDED %r: dataclass-typed (accepts a nested JSON config) per its own help text" % flag, file=sys.stderr)
        return None

    if default_text is not None and INT_RE.match(default_text):
        return {"key": key, "flag": flag, "group": block.group, "type": "FieldInt", "help": help_text, "default": default_text}
    if default_text is not None and FLOAT_RE.match(default_text):
        return {"key": key, "flag": flag, "group": block.group, "type": "FieldFloat", "help": help_text, "default": default_text}
    if "comma-separated" in help_text.lower():
        return {"key": key, "flag": flag, "group": block.group, "type": "FieldStringList", "help": help_text, "default": default_text or ""}

    return {"key": key, "flag": flag, "group": block.group, "type": "FieldString", "help": help_text, "default": default_text or ""}


def go_string_literal(s):
    s = s.replace("\\", "\\\\").replace('"', '\\"')
    s = s.replace("\n", " ").replace("\t", " ")
    return '"' + s + '"'


def go_string_slice(items):
    return "[]string{" + ", ".join(go_string_literal(i) for i in items) + "}"


def go_float_ptr(value):
    if value is None:
        return "nil"
    return "floatPtr(%s)" % repr(float(value))


def entry_to_go(e, key):
    e = dict(e)
    e["help"] = truncate_help(sanitize_ascii(e.get("help", ""), key))
    e["default"] = sanitize_ascii(e.get("default", ""), key)
    lo, hi = KNOWN_CONSTRAINTS.get(key, (None, None))

    parts = [
        "Key: %s" % go_string_literal(e["key"]),
        "Flag: %s" % go_string_literal(e["flag"]),
        "Group: %s" % go_string_literal(e["group"]),
        "Type: %s" % e["type"],
        "Help: %s" % go_string_literal(e["help"]),
    ]
    if e["type"] == "FieldEnum":
        choices = [sanitize_ascii(c, key) for c in e.get("enum_choices", [])]
        parts.append("EnumChoices: %s" % go_string_slice(choices))
        if e.get("has_none_choice"):
            parts.append("HasNoneChoice: true")
    if e["type"] == "FieldBool" and e.get("negation_flag"):
        parts.append("NegationFlag: %s" % go_string_literal(e["negation_flag"]))
    if e.get("default"):
        parts.append("Default: %s" % go_string_literal(e["default"]))
    if lo is not None:
        parts.append("MinInclusive: %s" % go_float_ptr(lo))
    if hi is not None:
        parts.append("MaxInclusive: %s" % go_float_ptr(hi))
    return "\t{" + ", ".join(parts) + "},"


GO_FIELD_TYPE = {
    "FieldString": "*string", "FieldInt": "*int", "FieldFloat": "*float64",
    "FieldBool": "*bool", "FieldEnum": "*string", "FieldStringList": "[]string",
}


def struct_field_name(key):
    return "".join(part.capitalize() for part in key.split("_"))


def build_go_source(entries, vllm_version, source, generated_at):
    lines = []
    lines.append("// SPDX-License-Identifier: AGPL-3.0-or-later")
    lines.append("")
    lines.append("package engines")
    lines.append("")
    lines.append("// Code generated by scripts/gen_vllm_catalog.py, then hand-reviewed - see")
    lines.append("// that script's own module docstring for the review checklist and the")
    lines.append("// regeneration runbook. DO NOT regenerate casually: this file is meant to")
    lines.append("// be hand-edited after generation (a bad type inference fixed, an overlong")
    lines.append("// help string trimmed, a NegationFlag double-checked), and a careless")
    lines.append("// re-run clobbers those edits.")
    lines.append("//")
    lines.append("// Pinned to vLLM %s, scraped from:" % vllm_version)
    lines.append("//   %s" % source)
    lines.append("// Generated: %s" % generated_at)
    lines.append("//")
    lines.append("// Confidence: most of these entries have zero real-hardware confirmation -")
    lines.append("// they are transcribed from vLLM's own published docs, which is reliable for")
    lines.append("// a flag's existence and rough shape, not a substitute for having actually")
    lines.append("// run it. The dozen flags below remain the only ones with real production")
    lines.append("// launch-log confirmation (PLANNING.md's 2026-08-17 and 2026-08-19 Decisions")
    lines.append("// Log entries), and vllm_catalog_test.go's regression table pins them:")
    lines.append("// tensor_parallel_size, gpu_memory_utilization, dtype, quantization,")
    lines.append("// max_model_len, served_model_name, kv_cache_dtype, max_num_batched_tokens,")
    lines.append("// max_num_seqs, enable_chunked_prefill, enable_auto_tool_choice,")
    lines.append("// tool_call_parser. The last two are not on the scraped EngineArgs docs page")
    lines.append("// at all - they are vllm serve's own OpenAI-server CLI flags, carried")
    lines.append("// forward by hand (see SUPPLEMENTARY_ENTRIES in the generation script) since")
    lines.append("// this project already relies on them with real launch-log confirmation.")
    lines.append("//")
    lines.append("// Numeric MinInclusive/MaxInclusive are set only for four of the flags")
    lines.append("// above (gpu_memory_utilization's own real bound is asymmetric - exclusive")
    lines.append("// at zero, inclusive at one - and is instead a named special case in")
    lines.append("// ValidateParams) with that same real confirmation; every other numeric")
    lines.append("// field is deliberately unconstrained rather than guessed from docs prose.")
    lines.append("//")
    lines.append("// To regenerate for a new vLLM version: see the runbook in")
    lines.append("// scripts/gen_vllm_catalog.py's module docstring.")
    lines.append("")
    lines.append("// floatPtr is a small literal helper so the table below can write a bound")
    lines.append("// inline instead of a block of named variables.")
    lines.append("func floatPtr(f float64) *float64 { return &f }")
    lines.append("")
    lines.append("var vllmCatalog = []CatalogEntry{")
    for e in entries:
        lines.append(entry_to_go(e, e["key"]))
    lines.append("}")
    lines.append("")

    lines.append("// vllmParams is generated in lockstep with vllmCatalog above (same script")
    lines.append("// run) so the two can never drift apart between regenerations. ExtraArgs is")
    lines.append("// the one hand-added field - it is not a vLLM flag, it is Sparky's own")
    lines.append("// escape hatch for anything this catalog does not cover.")
    lines.append("type vllmParams struct {")
    seen_fields = set()
    for e in entries:
        field = struct_field_name(e["key"])
        if field in seen_fields:
            print("  WARNING: duplicate Go field name %r for key %r - check for a key collision" % (field, e["key"]), file=sys.stderr)
            continue
        seen_fields.add(field)
        go_type = GO_FIELD_TYPE[e["type"]]
        lines.append('\t%s %s `json:"%s,omitempty"`' % (field, go_type, e["key"]))
    lines.append('\tExtraArgs []string `json:"extra_args,omitempty"`')
    lines.append("}")
    lines.append("")
    return "\n".join(lines)


def fetch_source(source):
    if source.startswith("http://") or source.startswith("https://"):
        # docs.vllm.ai returns 403 to urllib's default User-Agent string -
        # a real browser-looking one is enough to get past that.
        req = urllib.request.Request(source, headers={"User-Agent": "Mozilla/5.0 (compatible; sparky-catalog-gen/1.0)"})
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.read().decode("utf-8")
    with open(source, encoding="utf-8") as f:
        return f.read()


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--source", required=True, help="URL or local file path for vLLM's engine_args docs page")
    ap.add_argument("--vllm-version", required=True, help="the vLLM release this page documents, e.g. v0.34.0")
    ap.add_argument("--out", required=True, help="output path for the generated Go source, e.g. internal/engines/vllm_catalog.go")
    ap.add_argument("--generated-at", default=None, help="override the generation date recorded in the header comment (YYYY-MM-DD); defaults to today")
    args = ap.parse_args()

    raw_html = fetch_source(args.source)
    parser = EngineArgsParser()
    parser.feed(raw_html)

    entries = []
    seen_keys = set()
    for block in parser.blocks:
        entry = classify(block)
        if entry is None:
            continue
        if entry["key"] in seen_keys:
            print("  WARNING: duplicate key %r (flag %r) - keeping the first occurrence" % (entry["key"], entry["flag"]), file=sys.stderr)
            continue
        override = MANUAL_OVERRIDES.get(entry["key"])
        if override:
            print("  OVERRIDE %r: %s" % (entry["key"], override), file=sys.stderr)
            entry.update(override)
        seen_keys.add(entry["key"])
        entries.append(entry)

    unused_overrides = set(MANUAL_OVERRIDES) - seen_keys
    if unused_overrides:
        print("  WARNING: MANUAL_OVERRIDES names keys not found in the scrape: %s" % sorted(unused_overrides), file=sys.stderr)

    for extra in SUPPLEMENTARY_ENTRIES:
        if extra["key"] in seen_keys:
            print("  WARNING: supplementary entry %r collides with a scraped key - skipping the supplementary one" % extra["key"], file=sys.stderr)
            continue
        seen_keys.add(extra["key"])
        entries.append(extra)

    unknown_constraints = set(KNOWN_CONSTRAINTS) - seen_keys
    if unknown_constraints:
        print("  WARNING: KNOWN_CONSTRAINTS names keys not found in the scrape: %s" % sorted(unknown_constraints), file=sys.stderr)

    generated_at = args.generated_at or datetime.date.today().isoformat()

    source_text = build_go_source(entries, args.vllm_version, args.source, generated_at)
    with open(args.out, "w", encoding="utf-8") as f:
        f.write(source_text)

    print("wrote %d catalog entries to %s" % (len(entries), args.out), file=sys.stderr)

    try:
        subprocess.run(["gofmt", "-w", args.out], check=True)
    except (OSError, subprocess.CalledProcessError) as e:
        print("  WARNING: gofmt -w failed (%s) - format the file by hand before committing" % e, file=sys.stderr)


if __name__ == "__main__":
    main()
