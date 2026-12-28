# Shared voice pipeline

Wire-pod can ask a shared voice service before its configured AI model
answers an unmatched request. First enable AI answers in the normal
wire-pod settings. Then set `WIREPOD_VOICE_PIPELINE_URL` to the service's
full HTTPS completion URL. A service on the same host can use loopback
HTTP. Optional `WIREPOD_VOICE_PIPELINE_TOKEN` supplies a Bearer token.
`WIREPOD_VOICE_PIPELINE_MODEL` defaults to `vector`.

The request uses a non-streaming chat completion envelope with the
transcribed question in one user message. If
`WIREPOD_VOICE_PIPELINE_FIXED_MODELS` names a comma-separated list of
allowed response models, wire-pod first tries the `actions` and
`deterministic` stages. It selects a stage with the
`X-Pipeline-Stage` header and accepts a response only when the
JSON `model` is on that list.

Set `WIREPOD_VOICE_PIPELINE_FALLBACK=1` to also ask the full pipeline
without a stage header. Use HTTP 204 to indicate that a stage did
not answer. A successful response contains a single assistant message.

```json
{
  "model": "local-actions",
  "choices": [{"message": {"content": "The living room lights are on."}}]
}
```

Wire-pod speaks the returned text through its usual behavior control.
An offline service, an invalid response, or a stage that declines the
request leaves the existing AI fallback available.

## Local command registry

Set `WIREPOD_VOICE_COMMANDS_FILE` to an optional JSON file of exact
voice commands. Wire-pod checks these commands before asking the shared
service. Patterns are case-insensitive, match the entire phrase, and are
evaluated in file order. The `vector` table defines the robot's response
to each command and to unknown slash tokens.

```json
{
  "schema": 1,
  "max_utterance_chars": 80,
  "strip_chars": ".!?",
  "unknown_slash": "/[a-z0-9-]+",
  "commands": [
    {"id": "greeting", "pattern": "say hello|/hello"}
  ],
  "surfaces": {
    "vector": {
      "greeting": {"do": "reply", "say": "Hello."},
      "unsupported": {"do": "pass"}
    }
  }
}
```

An entry can speak fixed text (`reply`), clear remembered chat for the
requesting robot and speak a confirmation (`clear`), ask the fixed
voice service stages for status (`status`), or continue normally (`pass`).
