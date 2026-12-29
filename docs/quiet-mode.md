# Quiet mode

Quiet mode mutes an enrolled Vector and requests reserve control. Wire-Pod persists your choice in `quietMode.json` alongside the robot enrollment data and reconnects when the robot becomes available. Turning Quiet mode off releases control and restores the exact original volume. If the robot is offline during restore, the status reports `pending_restore`.

Set `WIREPOD_QUIET_MODE=1` for the Wire-Pod process and restart it to enable the endpoints. Use the robot's enrolled serial for `<serial>`.

- `GET /api-sdk/quiet_mode?serial=<serial>` reads status without contacting Vector.
- `POST /api-sdk/quiet_mode?serial=<serial>&enable=true` turns Quiet mode on.
- `POST /api-sdk/quiet_mode?serial=<serial>&enable=false` turns Quiet mode off and requests volume restoration.

An offline robot can show `enabled: true` before Quiet mode is active. Use `muted` and `holding_reserve` to see when both changes have taken effect. An unreadable volume or a failed save leaves the volume alone and sets `last_error`.

The camera remains available in Quiet mode. Cryosleep blocks the camera.
