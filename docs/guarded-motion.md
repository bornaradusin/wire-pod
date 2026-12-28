# Guarded SDK movement

Set `WIREPOD_SAFE_MOTION=1` to enable the SDK motion endpoints. Send a
POST with the robot's enrolled `serial` and the listed parameters in
the query string or form body. Use a wire-pod Bearer access key or a
signed-in session. Movement uses the robot's existing SDK behavior
control session.

| Route under `/api-sdk/` | Parameters |
| --- | --- |
| `move_wheels` | `lw`, `rw` in mm/s, and `duration_ms` |
| `drive_straight` | `dist_mm`, optional `speed_mmps` |
| `turn_in_place` | `angle_deg`, optional `speed_dps` |
| `set_head_angle` | `angle_deg` |
| `set_lift_height` | `height_pct` |
| `stop_motors` | `serial` only |

Timed wheel commands stop at the requested duration, clipped to 50–5000
ms. The guarded commands read the robot's state before moving. Wheel
moves stop when the robot reports a cliff, lift-off or a fall, or when
state updates stop arriving. The dashboard and AI commands share wheel
ownership with these routes. Forward
distance requests use the proximity reading to leave a standoff. The
guarded route also accepts the legacy `lspeed` and `rspeed` arguments
for a timed wheel request.
