#!/usr/bin/env python3
"""Validate a content-only wire-pod plugin manifest and emit a deterministic .wpplugin ZIP."""
import hashlib
import json
import re
import sys
import zipfile
from pathlib import Path
from typing import NoReturn

FORBIDDEN = frozenset({"exec", "execargs", "luascript", "shell", "command", "script"})
SAFE_ID = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
SAFE_ICON = re.compile(r"^[a-z0-9][a-z0-9-]{0,63}$")
SAFE_KINDS = frozenset({"", "intent_pack", "command_pack", "plugin_bundle"})
ALLOWED_TOP = frozenset({
    "schema", "version", "id", "name", "author",
    "versionName", "description", "icon", "kind", "intents",
})
ALLOWED_INTENT = frozenset({
    "name", "description", "utterances", "intent", "params", "issystem",
})
MAX_MANIFEST_BYTES = 512 * 1024
MAX_INTENTS = 64
MAX_UTTERANCES = 64
# Byte lengths mirror Go len(s) checks in chipper/pkg/wirepod/pluginstore/catalog.go.
MAX_NAME_BYTES = 128
MAX_VERSION_NAME_BYTES = 64
MAX_TEXT_BYTES = 1024
MAX_UTTERANCE_BYTES = 160
MAX_PARAM_BYTES = 1024
MIN_ASCII_WORD_LEN = 4  # mirrors minASCIIWordLen in pluginstore/phrases.go
ALLOWED_PARAMS = frozenset({"paramname", "paramvalue"})


def fail(msg: str) -> NoReturn:
    print(f"build-bundle: ERROR: {msg}", file=sys.stderr)
    sys.exit(1)


def load_manifest(path: Path) -> dict:
    if not path.is_file():
        fail(f"manifest not found: {path}")
    raw = path.read_bytes()
    if len(raw) > MAX_MANIFEST_BYTES:
        fail("manifest.json exceeds 512 KiB")
    try:
        doc = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        fail(f"invalid JSON: {exc}")
    if not isinstance(doc, dict):
        fail("manifest root must be a JSON object")
    return doc


def validate_top_level(doc: dict) -> tuple[str, int]:
    for key in doc:
        if key.lower() in FORBIDDEN:
            fail(f"forbidden executable field in manifest: {key}")
        if key not in ALLOWED_TOP:
            fail(f"unknown manifest field: {key}")
    if doc.get("schema") != "wirepod_plugin_bundle":
        fail(f"unexpected schema: {doc.get('schema')!r}")
    pid = doc.get("id", "")
    if not isinstance(pid, str) or ".." in pid or not SAFE_ID.match(pid):
        fail(f"unsafe plugin id: {pid!r}")
    ver = doc.get("version")
    if not isinstance(ver, int) or isinstance(ver, bool) or ver < 1:
        fail(f"invalid version: {ver!r}")
    icon = doc.get("icon", "puzzle-piece")
    if icon and (not isinstance(icon, str) or not SAFE_ICON.match(icon)):
        fail(f"invalid icon: {icon!r}")
    if doc.get("kind", "intent_pack") not in SAFE_KINDS:
        fail(f"unsupported kind: {doc.get('kind')!r}")
    check_str(doc.get("name"), "name", MAX_NAME_BYTES)
    check_str(doc.get("author"), "author", MAX_TEXT_BYTES)
    check_str(doc.get("description"), "description", MAX_TEXT_BYTES)
    check_str(doc.get("versionName"), "versionName", MAX_VERSION_NAME_BYTES)
    return pid, ver


def check_str(value: object, field: str, max_bytes: int, *, required: bool = False, trim: bool = False) -> None:
    """Explicit (survives python -O) string validation mirroring Go byte-len checks."""
    if value is None and not required:
        return
    if not isinstance(value, str):
        fail(f"{field} must be a string")
    checked = value.strip() if trim else value
    if required and not checked:
        fail(f"{field} is required (non-whitespace)")
    if len(checked.encode("utf-8")) > max_bytes:
        fail(f"{field} exceeds {max_bytes} bytes")


def check_utterance(utt: str, field: str) -> None:
    """Mirror pluginstore.checkUtterance: wire-pod matches phrases by substring."""
    key = utt.strip().lower()
    letters = sum(1 for ch in key if ch.isalnum())
    if key.startswith("*"):
        fail(f"{field}: wildcard phrases are not allowed")
    if letters == 0:
        fail(f"{field}: phrase has no letters")
    if key.isascii() and len(key.split()) == 1 and letters < MIN_ASCII_WORD_LEN:
        fail(f"{field}: a single word needs at least {MIN_ASCII_WORD_LEN} letters")


def validate_intents(intents: object) -> None:
    if not isinstance(intents, list) or not (1 <= len(intents) <= MAX_INTENTS):
        fail(f"intents must be a list of 1..{MAX_INTENTS} objects")
    for idx, item in enumerate(intents):
        if not isinstance(item, dict):
            fail(f"intent[{idx}] must be an object")
        for key in item:
            if key.lower() in FORBIDDEN:
                fail(f"forbidden executable field in intent[{idx}]: {key}")
            if key not in ALLOWED_INTENT:
                fail(f"unknown field in intent[{idx}]: {key}")
        utts = item.get("utterances")
        if not isinstance(utts, list) or not (1 <= len(utts) <= MAX_UTTERANCES):
            fail(f"intent[{idx}].utterances must contain 1..{MAX_UTTERANCES} strings")
        for uidx, utt in enumerate(utts):
            check_str(utt, f"intent[{idx}].utterances[{uidx}]", MAX_UTTERANCE_BYTES, required=True, trim=True)
            check_utterance(utt, f"intent[{idx}].utterances[{uidx}]")
        check_str(item.get("name"), f"intent[{idx}].name", MAX_NAME_BYTES, required=True, trim=True)
        check_str(item.get("intent"), f"intent[{idx}].intent", MAX_NAME_BYTES, required=True, trim=True)
        check_str(item.get("description"), f"intent[{idx}].description", MAX_TEXT_BYTES)
        validate_params(item.get("params"), idx)
        issystem = item.get("issystem")
        if issystem is not None and not isinstance(issystem, bool):
            fail(f"intent[{idx}].issystem must be a boolean")
        if issystem:
            fail(f"intent[{idx}].issystem needs an executable and cannot work in a bundle")


def validate_params(params: object, idx: int) -> None:
    if params is None:
        return
    if not isinstance(params, dict):
        fail(f"intent[{idx}].params must be an object")
    for key, value in params.items():
        if key.lower() in FORBIDDEN:
            fail(f"forbidden executable field in intent[{idx}].params: {key}")
        if key not in ALLOWED_PARAMS:
            fail(f"unknown field in intent[{idx}].params: {key}")
        check_str(value, f"intent[{idx}].params.{key}", MAX_PARAM_BYTES)


def write_bundle(doc: dict, out_path: Path) -> tuple[int, str]:
    canonical = json.dumps(doc, indent=2, ensure_ascii=False).encode("utf-8") + b"\n"
    zi = zipfile.ZipInfo(filename="manifest.json", date_time=(2026, 1, 1, 0, 0, 0))
    zi.compress_type = zipfile.ZIP_DEFLATED
    zi.external_attr = 0o644 << 16
    tmp_path = out_path.with_suffix(out_path.suffix + ".tmp")
    with zipfile.ZipFile(tmp_path, mode="w") as zf:
        zf.writestr(zi, canonical)
    tmp_path.replace(out_path)
    blob = out_path.read_bytes()
    return len(blob), hashlib.sha256(blob).hexdigest()


def main() -> int:
    if len(sys.argv) < 2 or len(sys.argv) > 3:
        print("Usage: pack_bundle.py <manifest.json> [out.wpplugin]", file=sys.stderr)
        return 2
    manifest_path = Path(sys.argv[1])
    doc = load_manifest(manifest_path)
    pid, ver = validate_top_level(doc)
    validate_intents(doc.get("intents"))
    out_path = Path(sys.argv[2]) if len(sys.argv) == 3 else manifest_path.parent / f"{pid}-{ver}.wpplugin"
    size, digest = write_bundle(doc, out_path)
    print(f"{out_path} {size} {digest}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
