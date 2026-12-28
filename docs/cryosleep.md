# Cryosleep

Set `WIREPOD_CRYOSLEEP=1` in the wire-pod service environment to enable
this optional integration. It applies per enrolled Vector. The robot
firmware must expose the local animation and engine consoles on ports
8889 and 8888. Keep those ports on the trusted robot network.

Use the wire-pod access key as a Bearer credential or make the request
from a signed-in browser session. Supply the enrolled robot's serial.

```sh
curl -fsS -X POST -H "Authorization: Bearer $WIREPOD_KEY" \
  "http://wire-pod.local:8080/api-sdk/cryo_mute?serial=00ab0001&muted=true"

curl -fsS -H "Authorization: Bearer $WIREPOD_KEY" \
  "http://wire-pod.local:8080/api-sdk/cryo_mute?serial=00ab0001"

curl -fsS -X POST -H "Authorization: Bearer $WIREPOD_KEY" \
  "http://wire-pod.local:8080/api-sdk/cryo_mute?serial=00ab0001&muted=false"
```

A successful GET reports both `pod_gated` and `robot_muted`. For a
fully applied Cryosleep request both are true. Wire-pod stores the gate
in its Jdocs directory and reapplies the runtime settings after a robot
reboot when it detects that they have reset.

While gated, the voice service returns silent final responses, the live
camera stream closes, and the SDK routes for taking a photo and remotely
triggering voice are locked. The robot runtime is instructed to force
sleep, suppress wake-word response and mic processing, and mute audio.
Turning Cryosleep off clears those runtime overrides. If the robot is
unreachable or rejects a change, the API returns an error with the
current `pod_gated` state. Retry the unmute request after restoring the
connection. Clear Cryosleep on each affected robot before disabling the
integration.
