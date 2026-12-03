#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Hermetic tests for gen_vllm_catalog.py's parsing/classification logic.

Runs against hand-written HTML snippets matching the real markup pattern
confirmed against vLLM's own docs page - no live fetch, no network. Mirrors
.claude/hooks/guard_test.py as this repo's precedent for testing its one
piece of non-Go tooling.

    python3 -I scripts/gen_vllm_catalog_test.py
"""
import importlib.util
import pathlib
import sys
import unittest

_MODULE_PATH = pathlib.Path(__file__).resolve().parent / "gen_vllm_catalog.py"
_spec = importlib.util.spec_from_file_location("gen_vllm_catalog", _MODULE_PATH)
gen = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(gen)


def parse_blocks(html_fragment):
    parser = gen.EngineArgsParser()
    parser.feed(html_fragment)
    return parser.blocks


class ParsingTests(unittest.TestCase):
    def test_group_tracking_h2_and_h3(self):
        html = (
            "<h2>EngineArgs</h2>"
            '<h4><code>--shutdown-timeout</code></h4><dl><dd>Timeout.</dd><dd>Default: <code>0</code></dd></dl>'
            "<h3>ModelConfig</h3>"
            '<h4><code>--dtype</code></h4><dl><dd>Possible choices: <code>auto</code>, <code>half</code></dd></dl>'
        )
        blocks = parse_blocks(html)
        self.assertEqual(blocks[0].group, "EngineArgs")
        self.assertEqual(blocks[1].group, "ModelConfig")

    def test_strips_pilcrow_from_group_and_flag_name(self):
        html = (
            '<h2>ModelConfig<a class="headerlink" href="#x">' + gen.PILCROW + "</a></h2>"
            '<h4><code>--seed</code><a class="headerlink" href="#x">' + gen.PILCROW + "</a></h4>"
            "<dl><dd>Random seed.</dd><dd>Default: <code>0</code></dd></dl>"
        )
        blocks = parse_blocks(html)
        self.assertEqual(blocks[0].group, "ModelConfig")
        entry = gen.classify(blocks[0])
        self.assertEqual(entry["flag"], "--seed")

    def test_dd_order_independent_possible_choices_before_help(self):
        # Real example: --logprobs-mode has "Possible choices" first, then
        # help, then "Default" last - not the Help/choices/Default order
        # every other observed example uses.
        html = (
            "<h2>G</h2>"
            "<h4><code>--logprobs-mode</code></h4><dl>"
            "<dd>Possible choices: <code>raw_logprobs</code>, <code>raw_logits</code></dd>"
            "<dd>Indicates the content returned.</dd>"
            "<dd>Default: <code>raw_logprobs</code></dd>"
            "</dl>"
        )
        entry = gen.classify(parse_blocks(html)[0])
        self.assertEqual(entry["type"], "FieldEnum")
        self.assertEqual(sorted(entry["enum_choices"]), ["raw_logits", "raw_logprobs"])
        self.assertEqual(entry["help"], "Indicates the content returned.")

    def test_nested_tags_inside_dd_are_flattened(self):
        html = (
            "<h2>G</h2>"
            "<h4><code>--dtype</code></h4><dl>"
            "<dd>Possible choices: <code>auto</code>, <code>half</code></dd>"
            "<dd><p>Data type for weights:</p><ul><li>\"auto\" picks one.</li></ul></dd>"
            "<dd>Default: <code>auto</code></dd>"
            "</dl>"
        )
        entry = gen.classify(parse_blocks(html)[0])
        self.assertNotIn("<", entry["help"])
        self.assertIn("Data type for weights:", entry["help"])


class ClassificationTests(unittest.TestCase):
    def _entry(self, html):
        return gen.classify(parse_blocks(html)[0])

    def test_enum_strips_none_into_has_none_choice(self):
        html = (
            "<h2>G</h2><h4><code>--dcp-comm-backend</code></h4><dl>"
            "<dd>Possible choices: <code>a2a</code>, <code>ag_rs</code>, <code>None</code></dd>"
            "</dl>"
        )
        entry = self._entry(html)
        self.assertEqual(entry["type"], "FieldEnum")
        self.assertNotIn("None", entry["enum_choices"])
        self.assertTrue(entry["has_none_choice"])

    def test_bool_single_alias_no_negation(self):
        html = (
            "<h2>G</h2><h4><code>--disable-log-stats</code></h4><dl>"
            "<dd>Disable logging statistics.</dd><dd>Default: <code>False</code></dd>"
            "</dl>"
        )
        entry = self._entry(html)
        self.assertEqual(entry["type"], "FieldBool")
        self.assertEqual(entry["negation_flag"], "")

    def test_bool_no_prefix_negation_pair(self):
        html = (
            "<h2>G</h2><h4><code>--trust-remote-code</code>, <code>--no-trust-remote-code</code></h4><dl>"
            "<dd>Trust remote code.</dd><dd>Default: <code>False</code></dd>"
            "</dl>"
        )
        entry = self._entry(html)
        self.assertEqual(entry["type"], "FieldBool")
        self.assertEqual(entry["negation_flag"], "--no-trust-remote-code")

    def test_bool_enable_disable_negation_pair_either_order(self):
        html_enable_first = (
            "<h2>G</h2><h4><code>--enable-chunked-prefill</code>, <code>--disable-chunked-prefill</code></h4>"
            "<dl><dd>Chunk prefill.</dd></dl>"
        )
        entry = self._entry(html_enable_first)
        self.assertEqual(entry["type"], "FieldBool")
        self.assertEqual(entry["negation_flag"], "--disable-chunked-prefill")

        html_disable_first = (
            "<h2>G</h2><h4><code>--disable-sliding-window</code>, <code>--enable-sliding-window</code></h4>"
            "<dl><dd>Sliding window.</dd><dd>Default: <code>False</code></dd></dl>"
        )
        entry2 = self._entry(html_disable_first)
        self.assertEqual(entry2["type"], "FieldBool")
        self.assertEqual(entry2["negation_flag"], "--enable-sliding-window")

    def test_short_alias_discarded_not_treated_as_negation(self):
        html = (
            "<h2>G</h2><h4><code>--tensor-parallel-size</code>, <code>-tp</code></h4>"
            "<dl><dd>Number of tensor parallel groups.</dd><dd>Default: <code>1</code></dd></dl>"
        )
        entry = self._entry(html)
        self.assertEqual(entry["type"], "FieldInt")
        self.assertNotIn("negation_flag", entry)

    def test_second_long_alias_that_is_not_a_negation_pair_is_not_a_bool(self):
        # Real example: --gpu-memory-utilization / --device-memory-utilization
        # is a rename for non-GPU installs, not a boolean toggle - the names
        # do not share an enable-/disable-/no- relationship, and there is no
        # clean True/False Default, so this must not become FieldBool.
        html = (
            "<h2>G</h2><h4><code>--gpu-memory-utilization</code>, <code>--device-memory-utilization</code></h4>"
            "<dl><dd>The fraction of memory to use. If unspecified, 1.0 or 0.92 depending on config.</dd></dl>"
        )
        entry = self._entry(html)
        self.assertNotEqual(entry["type"], "FieldBool")

    def test_three_aliases_short_in_middle_position(self):
        # Real example: --enable-expert-parallel, -ep, --disable-expert-parallel
        html = (
            "<h2>G</h2><h4><code>--enable-expert-parallel</code>, <code>-ep</code>, "
            "<code>--disable-expert-parallel</code></h4><dl><dd>Expert parallel.</dd></dl>"
        )
        entry = self._entry(html)
        self.assertEqual(entry["type"], "FieldBool")
        self.assertEqual(entry["negation_flag"], "--disable-expert-parallel")

    def test_int_default(self):
        html = "<h2>G</h2><h4><code>--seed</code></h4><dl><dd>Seed.</dd><dd>Default: <code>0</code></dd></dl>"
        self.assertEqual(self._entry(html)["type"], "FieldInt")

    def test_float_default(self):
        html = "<h2>G</h2><h4><code>--x</code></h4><dl><dd>X.</dd><dd>Default: <code>0.5</code></dd></dl>"
        self.assertEqual(self._entry(html)["type"], "FieldFloat")

    def test_comma_separated_help_is_string_list(self):
        html = (
            "<h2>G</h2><h4><code>--device-ids</code></h4><dl>"
            '<dd>Comma-separated physical GPU device IDs (e.g. "2,3,5,7").</dd>'
            "</dl>"
        )
        self.assertEqual(self._entry(html)["type"], "FieldStringList")

    def test_plain_string_default(self):
        html = "<h2>G</h2><h4><code>--revision</code></h4><dl><dd>The revision.</dd></dl>"
        self.assertEqual(self._entry(html)["type"], "FieldString")

    def test_nested_dict_default_is_excluded(self):
        html = "<h2>G</h2><h4><code>--hf-overrides</code></h4><dl><dd>Overrides.</dd><dd>Default: <code>{}</code></dd></dl>"
        self.assertIsNone(self._entry(html))

    def test_nested_list_default_without_comma_separated_help_is_excluded(self):
        html = "<h2>G</h2><h4><code>--ignore-patterns</code></h4><dl><dd>Patterns to ignore.</dd><dd>Default: <code>['x']</code></dd></dl>"
        self.assertIsNone(self._entry(html))

    def test_excluded_flag_model_is_dropped(self):
        html = "<h2>ModelConfig</h2><h4><code>--model</code></h4><dl><dd>The model.</dd></dl>"
        self.assertIsNone(self._entry(html))


class NegationPairTests(unittest.TestCase):
    def test_no_prefix(self):
        self.assertTrue(gen.looks_like_negation_pair("trust-remote-code", "no-trust-remote-code"))
        self.assertTrue(gen.looks_like_negation_pair("no-trust-remote-code", "trust-remote-code"))

    def test_enable_disable_prefix(self):
        self.assertTrue(gen.looks_like_negation_pair("enable-chunked-prefill", "disable-chunked-prefill"))
        self.assertTrue(gen.looks_like_negation_pair("disable-sliding-window", "enable-sliding-window"))

    def test_unrelated_names_are_not_a_pair(self):
        self.assertFalse(gen.looks_like_negation_pair("gpu-memory-utilization", "device-memory-utilization"))
        self.assertFalse(gen.looks_like_negation_pair("quantization", "q"))


class AsciiSanitizationTests(unittest.TestCase):
    def test_curly_quotes_and_dashes_and_ellipsis(self):
        text = chr(0x2018) + "x" + chr(0x2019) + chr(0x2014) + chr(0x2026)
        out = gen.sanitize_ascii(text, "test_key")
        self.assertTrue(all(ord(c) < 128 for c in out))
        self.assertIn("'x'", out)
        self.assertIn("...", out)

    def test_no_ascii_fallback_becomes_a_space_not_glued_text(self):
        text = "engine" + chr(0x2192) + "worker"
        out = gen.sanitize_ascii(text, "test_key")
        self.assertEqual(out, "engine worker")

    def test_accented_letter_transliterates(self):
        out = gen.sanitize_ascii(chr(0x00E9), "test_key")  # e-acute
        self.assertTrue(all(ord(c) < 128 for c in out))


class HelpTruncationTests(unittest.TestCase):
    def test_short_help_unchanged(self):
        self.assertEqual(gen.truncate_help("short text"), "short text")

    def test_long_help_truncated_at_word_boundary(self):
        text = "word " * 200
        out = gen.truncate_help(text)
        self.assertLessEqual(len(out), gen.MAX_HELP_LEN + 3)
        self.assertTrue(out.endswith("..."))
        self.assertNotIn(" ...", out[-6:-3] + out[-3:])


class GoEmitTests(unittest.TestCase):
    def test_go_string_literal_escapes_quotes_and_backslashes(self):
        self.assertEqual(gen.go_string_literal('a "b" c\\d'), '"a \\"b\\" c\\\\d"')

    def test_struct_field_name_is_camel_case(self):
        self.assertEqual(gen.struct_field_name("tensor_parallel_size"), "TensorParallelSize")
        self.assertEqual(gen.struct_field_name("dtype"), "Dtype")


if __name__ == "__main__":
    unittest.main()
