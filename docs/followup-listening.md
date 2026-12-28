# Follow-up listening

Set `WIREPOD_FOLLOWUP_LISTEN=1` to let Vector listen for a follow-up
after a successfully spoken AI answer ending in a question. Wire-pod
releases behavior control before requesting the firmware's normal
knowledge question flow. A statement, an interrupted answer, or an
answer already ending with an explicit robot action follows its
existing behavior.

Wire-pod keeps the previous exchange in memory for up to 30 seconds
after inviting a reply. A new wake-word command starts a new turn, and
the automatic feature can invite up to two replies in succession.
The separate chat-history setting continues to control saved history.

Set `WIREPOD_FOLLOWUP_WINDOW` to a duration from `1s` through `2m` and
`WIREPOD_FOLLOWUP_MAX_DEPTH` to an integer from 1 through 8 to adjust
these limits.
