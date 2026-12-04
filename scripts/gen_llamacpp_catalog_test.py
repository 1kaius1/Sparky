#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Hermetic tests for gen_llamacpp_catalog.py's parsing/classification logic.

Runs against hand-written Markdown-table snippets matching the real format
confirmed against llama.cpp's own tools/server/README.md - no live fetch, no
network. Mirrors scripts/gen_vllm_catalog_test.py's own precedent for this
repo's one other piece of non-Go tooling.

    python3 -I scripts/gen_llamacpp_catalog_test.py
"""
import importlib.util
import pathlib
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parent / "gen_llamacpp_catalog.py"
_spec = importlib.util.spec_from_file_location("gen_llamacpp_catalog", _MODULE_PATH)
gen = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(gen)


def wrap_block(body):
    return "<!-- HELP_START -->\n" + body + "\n<!-- HELP_END -->\n"


class ParsingTests(unittest.TestCase):
    def test_group_tracking(self):
        text = wrap_block(
            "### Common params\n\n"
            "| Argument | Explanation |\n"
            "| -------- | ----------- |\n"
            "| `-t, --threads N` | number of threads (default: -1) |\n"
            "### Sampling params\n\n"
            "| Argument | Explanation |\n"
            "| -------- | ----------- |\n"
            "| `-s, --seed N` | RNG seed (default: -1) |\n"
        )
        entries = gen.parse_help_block(text)
        groups = {e["key"]: e["group"] for e in entries}
        self.assertEqual(groups["threads"], "Common params")
        self.assertEqual(groups["seed"], "Sampling params")

    def test_header_and_separator_rows_skipped(self):
        text = wrap_block(
            "### Common params\n\n"
            "| Argument | Explanation |\n"
            "| -------- | ----------- |\n"
            "| `--foo N` | a flag (default: 1) |\n"
        )
        entries = gen.parse_help_block(text)
        self.assertEqual(len(entries), 1)
        self.assertEqual(entries[0]["key"], "foo")

    def test_escaped_pipe_in_cell_does_not_break_row_split(self):
        # Real example: --cpu-strict <0\|1> - the backslash-escaped pipe
        # inside the placeholder must not be read as a column separator.
        text = wrap_block(
            "### Common params\n\n"
            "| `--cpu-strict <0\\|1>` | use strict CPU placement (default: 0) |\n"
        )
        entries = gen.parse_help_block(text)
        self.assertEqual(len(entries), 1)
        self.assertEqual(entries[0]["flag"], "--cpu-strict")
        self.assertEqual(sorted(entries[0]["enum_choices"]), ["0", "1"])

    def test_multiple_aliases_with_value_on_last_token(self):
        aliases, placeholder = gen.parse_aliases("`-t, --threads N`")
        self.assertEqual(aliases, ["-t", "--threads"])
        self.assertEqual(placeholder, "N")


class SplitTopLevelCommasTests(unittest.TestCase):
    def test_plain_comma_list(self):
        self.assertEqual(gen.split_top_level_commas("a, b, c"), ["a", " b", " c"])

    def test_comma_inside_curly_braces_is_not_a_split_point(self):
        # Real example: -sm, --split-mode {none,layer,row,tensor}
        parts = gen.split_top_level_commas("-sm, --split-mode {none,layer,row,tensor}")
        self.assertEqual(parts, ["-sm", " --split-mode {none,layer,row,tensor}"])

    def test_comma_inside_angle_brackets_is_not_a_split_point(self):
        # Real example: -dev, --device <dev1,dev2,..>
        parts = gen.split_top_level_commas("-dev, --device <dev1,dev2,..>")
        self.assertEqual(parts, ["-dev", " --device <dev1,dev2,..>"])


class ClassificationTests(unittest.TestCase):
    def _entry(self, flag_cell, explanation):
        aliases, placeholder = gen.parse_aliases(flag_cell)
        return gen.classify("Common params", aliases, placeholder, explanation)

    def test_curly_brace_enum(self):
        e = self._entry("`-sm, --split-mode {none,layer,row,tensor}`",
                         "how to split the model (default: layer)")
        self.assertEqual(e["type"], "FieldEnum")
        self.assertEqual(sorted(e["enum_choices"]), ["layer", "none", "row", "tensor"])
        self.assertEqual(e["flag"], "--split-mode")

    def test_square_bracket_pipe_enum(self):
        e = self._entry("`-fa, --flash-attn [on|off|auto]`",
                         "set Flash Attention use (default: auto)")
        self.assertEqual(e["type"], "FieldEnum")
        self.assertEqual(sorted(e["enum_choices"]), ["auto", "off", "on"])

    def test_angle_bracket_pipe_enum(self):
        e = self._entry("`--cpu-strict <0|1>`", "use strict CPU placement (default: 0)")
        self.assertEqual(e["type"], "FieldEnum")
        self.assertEqual(sorted(e["enum_choices"]), ["0", "1"])

    def test_angle_bracket_without_pipe_is_not_an_enum(self):
        # Real example: -dev, --device <dev1,dev2,..> - a comma list, not a
        # 2-choice enum - must fall through to comma-separated StringList.
        e = self._entry("`-dev, --device <dev1,dev2,..>`",
                         "comma-separated list of devices to use for offloading")
        self.assertNotEqual(e["type"], "FieldEnum")
        self.assertEqual(e["type"], "FieldStringList")

    def test_allowed_values_prose_enum(self):
        e = self._entry("`-ctk, --cache-type-k TYPE`",
                         "KV cache data type for K allowed values: f32, f16, bf16, q8_0 (default: f16)")
        self.assertEqual(e["type"], "FieldEnum")
        self.assertEqual(sorted(e["enum_choices"]), ["bf16", "f16", "f32", "q8_0"])

    def test_bool_true_false_vocabulary(self):
        e = self._entry("`-sp, --special`", "special tokens output enabled (default: false)")
        self.assertEqual(e["type"], "FieldBool")
        self.assertEqual(e["negation_flag"], "")

    def test_bool_enabled_disabled_vocabulary(self):
        e = self._entry("`--warmup, --no-warmup`", "whether to perform warmup (default: enabled)")
        self.assertEqual(e["type"], "FieldBool")
        self.assertEqual(e["negation_flag"], "--no-warmup")

    def test_int_default(self):
        e = self._entry("`-s, --seed N`", "RNG seed (default: -1)")
        self.assertEqual(e["type"], "FieldInt")

    def test_float_default(self):
        e = self._entry("`--temp N`", "temperature (default: 0.80)")
        self.assertEqual(e["type"], "FieldFloat")

    def test_comma_separated_help_is_string_list(self):
        e = self._entry("`--lora FNAME`", "path to LoRA adapter (use comma-separated values to load multiple adapters)")
        self.assertEqual(e["type"], "FieldStringList")

    def test_plain_string_fallback(self):
        e = self._entry("`--grammar GRAMMAR`", "BNF-like grammar to constrain generations")
        self.assertEqual(e["type"], "FieldString")

    def test_default_stops_at_first_comma(self):
        e = self._entry("`--mirostat N`",
                         "use Mirostat sampling (default: 0, 0 = disabled, 1 = Mirostat, 2 = Mirostat 2.0)")
        self.assertEqual(e["default"], "0")

    def test_env_segment_and_markdown_link_stripped_from_help(self):
        e = self._entry("`--swa-full`",
                         "use full-size SWA cache (default: false)<br/>[(more info)](https://example.com)<br/>(env: LLAMA_ARG_SWA_FULL)")
        self.assertNotIn("env:", e["help"])
        self.assertNotIn("more info", e["help"])
        self.assertNotIn("http", e["help"])

    def test_excluded_server_process_flag(self):
        self.assertIsNone(self._entry("`--api-key KEY`", "API key to use for authentication (default: none)"))

    def test_excluded_model_sourcing_flag(self):
        self.assertIsNone(self._entry("`-m, --model FNAME`", "model path to load"))

    def test_speculative_decoding_prefix_excluded(self):
        self.assertIsNone(self._entry("`--spec-draft-n-max N`", "number of tokens to draft (default: 3)"))

    def test_removed_flag_excluded(self):
        self.assertIsNone(self._entry(
            "`--draft, --draft-n, --draft-max N`",
            "the argument has been removed. use --spec-draft-n-max",
        ))


class ManualOverrideTests(unittest.TestCase):
    def test_n_gpu_layers_override_present_and_correct(self):
        override = gen.MANUAL_OVERRIDES["gpu_layers"]
        self.assertEqual(override["key"], "n_gpu_layers")
        self.assertEqual(override["type"], "FieldInt")

    def test_n_gpu_layers_constraint_keyed_by_overridden_name(self):
        self.assertIn("n_gpu_layers", gen.KNOWN_CONSTRAINTS)
        self.assertNotIn("gpu_layers", gen.KNOWN_CONSTRAINTS)


class HelpTruncationAndAsciiTests(unittest.TestCase):
    def test_short_help_unchanged(self):
        self.assertEqual(gen.truncate_help("short text"), "short text")

    def test_long_help_truncated(self):
        text = "word " * 200
        out = gen.truncate_help(text)
        self.assertLessEqual(len(out), gen.MAX_HELP_LEN + 3)
        self.assertTrue(out.endswith("..."))

    def test_ascii_sanitization(self):
        text = chr(0x2018) + "x" + chr(0x2019) + chr(0x2014)
        out = gen.sanitize_ascii(text, "test_key")
        self.assertTrue(all(ord(c) < 128 for c in out))


if __name__ == "__main__":
    unittest.main()
