# Optional HTTP intent classifier

Set `NEEDLE_URL` to a trusted classifier endpoint, for example
`http://127.0.0.1:8085/parse`. Wire-pod uses it for English voice commands
that match neither a built-in phrase nor a configured custom intent or
plugin. Requests send the transcribed phrase to the configured endpoint.

The endpoint receives a JSON POST with a text query and the tool
definitions supported by the current wire-pod build. For example, a
request with one representative tool would look like this.

```json
{
  "query": "make your eyes purple",
  "tools": [
    {
      "name": "set_eye_color",
      "description": "Change the color of the robot's eyes",
      "parameters": {
        "type": "object",
        "properties": {
          "color": {
            "type": "string",
            "enum": ["teal", "orange", "yellow", "blue", "purple", "green"]
          }
        },
        "required": ["color"]
      }
    }
  ]
}
```

Return HTTP 200 and a JSON object containing one call and its confidence.

```json
{
  "function_calls": [
    {"name": "set_eye_color", "arguments": {"color": "purple"}}
  ],
  "confidence": 0.94
}
```

Set `NEEDLE_MIN_CONFIDENCE` to adjust the default threshold of 0.7. An
empty call list or a call to `not_a_robot_command` lets wire-pod continue
its normal fallback. The same happens for timeouts, invalid arguments,
unknown commands and replies below the threshold. Wire-pod checks its
own fixed command mappings before sending any intent to the robot.

## Optional miss observer

Set both `NEEDLE_MISS_URL` and `NEEDLE_MISS_TOKEN` to send phrases from
unmatched classifier replies to a collector you operate. The URL must
use HTTPS or loopback HTTP. The collector receives a JSON POST with
a single `query` string and the token as Bearer authentication. For
example, the body can be `{"query":"could you doze for a spell"}`.

This sends transcribed speech to the collector. Enable it only for a
service you trust to receive that speech. Wire-pod continues handling
the request while a bounded queue delivers observations. Classifier
transport failures do not generate observations.
