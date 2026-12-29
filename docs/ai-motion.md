# Guarded AI motion commands

Switch on **The AI can move him** (Robots → your robot → Test features;
off by default, for every robot on this wire-pod) to allow its model to choose bounded wheel, turn, head and lift motions
in response to a direct request to move. The commands run inside the
existing AI behavior control session.

Wire-pod limits travel and rotation, checks recent robot state, and
uses the forward proximity reading when moving straight. It stops the
motors for a reported cliff, pickup or fall, or when movement loses
its robot-state stream. Each voice response can run up to four motions,
and a motor stop is still accepted at that limit.
