# Face brightness and microphone mute

Developer or OSKR robots that already permit root SSH can use optional
wire-pod endpoints for face brightness and the robot's own microphone
privacy mute.

Set both variables in the wire-pod service environment.

- `ROBOT_SSH_KEY_PATH` points to the private key authorized on the robot.
- `ROBOT_SSH_KNOWN_HOSTS` points to an OpenSSH known_hosts file containing
  the verified host key at the robot's enrolled IP address.

The endpoints are available when both settings exist. They require an
enrolled robot and a wire-pod Bearer access key or signed-in session.
Request parameters are sent in the query string.

| Method | Endpoint | Query parameters |
| --- | --- | --- |
| GET | `/api-sdk/backlight` | `serial` |
| POST | `/api-sdk/backlight` | `serial`, integer `level` from 0 to 20 |
| GET | `/api-sdk/mic_mute` | `serial` |
| POST | `/api-sdk/mic_mute` | `serial`, `muted=true` or `muted=false` |

Backlight responses contain the observed left and right levels. The
`level` field reports the lower of the two readings. Microphone reads
report the robot's saved privacy setting. A microphone change restarts
the robot software so the firmware can read that setting and update
the privacy lights. A successful change has `restarting=true` while
the firmware restarts. Expect momentary camera and SDK interruptions.
