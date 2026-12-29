# Follow-up listening

Switch on **Follow-up questions** (Robots → your robot → Test features;
off by default, for every robot on this wire-pod) to let Vector listen for a follow-up
after a successfully spoken AI answer ending in a question. Wire-pod
releases behavior control before requesting the firmware's normal
knowledge question flow. A statement, an interrupted answer, or an
answer already ending with an explicit robot action follows its
existing behavior.

Wire-pod keeps the previous exchange in memory for up to 30 seconds
after inviting a reply. A new wake-word command starts a new turn, and
the automatic feature can invite up to two replies in succession.
The separate chat-history setting continues to control saved history.
