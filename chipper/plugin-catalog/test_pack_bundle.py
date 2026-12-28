"""Parity tests for pack_bundle.py validation."""
import importlib.util
import io
import unittest
from contextlib import redirect_stderr
from pathlib import Path

_SPEC = importlib.util.spec_from_file_location("pack_bundle", Path(__file__).with_name("pack_bundle.py"))
pb = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(pb)


def manifest(**intent_overrides: object) -> dict:
    intent = {
        "name": "Say hi",
        "intent": "intent_greeting_hello",
        "utterances": ["say hi"],
        "params": {"paramname": "", "paramvalue": ""},
    }
    intent.update(intent_overrides)
    return {
        "schema": "wirepod_plugin_bundle",
        "version": 1,
        "id": "demo.hello",
        "name": "Demo",
        "versionName": "1.0.0",
        "intents": [intent],
    }


class PackBundleParityTest(unittest.TestCase):
    def assert_rejected(self, doc: dict, needle: str) -> None:
        err = io.StringIO()
        with redirect_stderr(err), self.assertRaises(SystemExit) as cm:
            pb.validate_top_level(doc)
            pb.validate_intents(doc.get("intents"))
        self.assertEqual(cm.exception.code, 1)
        self.assertIn(needle, err.getvalue())

    def test_short_and_wildcard_phrases_rejected(self) -> None:
        for bad in ("a", "the", " Hi ", "*", "* please", "?!", "?? !!"):
            with self.subTest(phrase=bad):
                self.assert_rejected(manifest(utterances=[bad]), "utterances[0]")

    def test_system_intent_rejected(self) -> None:
        self.assert_rejected(manifest(issystem=True), "issystem")

    def test_valid_manifest_accepted(self) -> None:
        doc = manifest(utterances=["  " + "x" * 160 + "  "], params={"paramvalue": "v" * 1024})
        pb.validate_top_level(doc)
        pb.validate_intents(doc["intents"])

    def test_utterance_too_long(self) -> None:
        self.assert_rejected(manifest(utterances=["x" * 161]), "utterances[0] exceeds 160")

    def test_utterance_multibyte_byte_len(self) -> None:
        self.assert_rejected(manifest(utterances=["é" * 81]), "utterances[0] exceeds 160")

    def test_utterance_whitespace_only(self) -> None:
        self.assert_rejected(manifest(utterances=["okay", " \t "]), "utterances[1] is required")

    def test_utterance_not_string(self) -> None:
        self.assert_rejected(manifest(utterances=[42]), "utterances[0] must be a string")

    def test_bad_params_key_forbidden(self) -> None:
        self.assert_rejected(manifest(params={"paramname": "a", "EXEC": "x"}), "forbidden executable field")

    def test_bad_params_key_unknown(self) -> None:
        self.assert_rejected(manifest(params={"paramname": "a", "extra": "x"}), "unknown field")

    def test_params_value_too_long(self) -> None:
        self.assert_rejected(manifest(params={"paramvalue": "v" * 1025}), "params.paramvalue exceeds 1024")

    def test_name_and_intent_whitespace_only(self) -> None:
        self.assert_rejected(manifest(name=" \t "), "intent[0].name is required")
        self.assert_rejected(manifest(intent="\n"), "intent[0].intent is required")

    def test_name_and_intent_length(self) -> None:
        self.assert_rejected(manifest(name="n" * 129), "intent[0].name exceeds 128")
        self.assert_rejected(manifest(intent="i" * 129), "intent[0].intent exceeds 128")

    def test_top_level_lengths(self) -> None:
        for field, limit in (("name", 128), ("versionName", 64), ("author", 1024), ("description", 1024)):
            with self.subTest(field=field):
                doc = manifest()
                doc[field] = "a" * (limit + 1)
                self.assert_rejected(doc, f"{field} exceeds {limit}")


if __name__ == "__main__":
    unittest.main()
