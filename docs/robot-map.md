# Robot map

The **Map** tab shows the map Vector keeps of the floor around him, where he is on it and the way he took. It is read only: looking at the map doesn't move him, wake him or take control of him.

Open it on the page: **Robots → your robot → Map**. Drag to move the map, scroll or pinch to zoom, and use **Save picture** to keep what you see as a PNG. **Follow him** keeps him in view while he drives; dragging the map turns it off. Press an entry in the key to hide or show that part of the map. His charger and cube show in their own colour, and his way fades out the older it gets. He doesn't send a map while he's asleep, so the map shows up when he wakes. The robot only sends his map while the tab is open.

- **Something in the way**: what he saw with his distance sensor, or an object he knows.
- **Felt, not seen**: he bumped into something the sensor missed.
- **Edge or drop**: a cliff sensor found no floor.

He starts a new map when he is picked up or loses track of where he is, so the map is only as old as his last ride in your hand.

Or use the API, with the robot's serial as `<serial>`:

- `GET /api-sdk/nav_map?serial=<serial>` returns the map, his position and his path in millimetres.
- Add `&since=<seq>` with the last answer's `seq` to leave out `cells` while the map hasn't changed.

Each cell is `[x, y, size, content]`: its middle, its edge length in millimetres and what is there, numbered as in the SDK's `NavNodeContentType`.
