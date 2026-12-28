# Robot map retention

Set `WIREPOD_MAP_RETENTION=1` to enable the optional map retention API.
It works with enrolled robots whose firmware provides the navigation
console on port 8888. Wire-pod applies a fixed set of map variables and
saves the requested profile in its Jdocs directory. Use a wire-pod
Bearer access key or a signed-in session.

- `GET /api-sdk/basal_map?serial=...` reads the saved setting and current
  firmware values.
- `POST /api-sdk/basal_map?serial=...&enable=true` applies longer
  retention. Optional integer durations are `cliff_ms`, `prox_ms`,
  `vision_ms` and `unrecognized_ms`. Each accepts 1000–86400000 ms.
- `POST /api-sdk/basal_map?serial=...&enable=false` restores the default
  retention settings. If the robot is offline, the saved restore request
  is applied once the firmware console responds.

Enabled profiles are checked and reapplied after firmware restarts.
The setting controls the lifetime of classes of observations in the
firmware map.
