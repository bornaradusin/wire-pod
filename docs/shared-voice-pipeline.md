# Shared voice pipeline

Wire-pod can use a shared voice service for robot actions, fixed replies,
and questions. Set `WIREPOD_VOICE_PIPELINE_URL` to the service's
full HTTPS completion URL. A service on the same host can use loopback
HTTP. Optional `WIREPOD_VOICE_PIPELINE_TOKEN` supplies a Bearer token.
`WIREPOD_VOICE_PIPELINE_MODEL` defaults to `vector`. To identify this
wire-pod instance to the service, set
`WIREPOD_VOICE_PIPELINE_IDENTITY_HEADER` to a custom `X-` header such as
`X-Voice-Peer` and set `WIREPOD_VOICE_PIPELINE_IDENTITY_VALUE` to the
value issued by the service.

The request uses a non-streaming chat completion envelope with the
transcribed question in one user message. If
`WIREPOD_VOICE_PIPELINE_FIXED_MODELS` names a comma-separated list of
allowed response models, wire-pod enables the `actions` and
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

Native voice requests handle alarms, reminders, tasks, and local
registry commands first. The shared actions stage then runs before
plugins, custom intents, and built-in commands. The deterministic
stage runs for unmatched requests, followed by the optional intent
classifier and the full pipeline. Knowledge graph requests try the
local registry and then the enabled stages in order. Only the full
pipeline receives follow-up conversation history.

Wire-pod speaks the returned text through its usual behavior control.
An unsuccessful response other than HTTP 204 stops the remaining
shared stages, since an action could already have run. The independent
AI fallback remains available if enabled in wire-pod settings. Set
`WIREPOD_VOICE_PIPELINE_REQUIRE_REPLY=1` with the full pipeline enabled
to speak a service error on such failures.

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
