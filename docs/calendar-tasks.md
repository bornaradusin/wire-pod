# Optional calendar tasks

Wire-pod can route explicit task commands to a configured task service, such as a CalDAV-backed service. With no task-service configuration, the built-in spoken reminder and alarm behavior is unchanged. Calendar task routing handles `add task ...` and `list my tasks`; spoken `remind me ...` requests remain with wire-pod's native reminder feature.

The service endpoint must implement the Wire-pod task API contract at `/v1/intents`, accept a bearer token, and return task records with `target` values. A due task can schedule its own notification and can add a CalDAV display alarm. The task service owns parsing and scheduling policy; wire-pod does not guess ambiguous dates.

Configure these environment variables for the wire-pod process:

- `VECTOR_TASK_API_URL`: full HTTPS URL to the service's `/v1/intents` endpoint. Loopback HTTP is suitable for a service on the same machine.
- `VECTOR_TASK_API_TOKEN`: bearer token. Keep it in the service manager's protected environment, not in source control or logs.
- `VECTOR_TASK_TARGETS`: JSON object mapping each robot's exact wire-pod device ID to the opaque target identifier accepted by the task service, for example `{"<device-id>":"<service-target>"}`. Configure only robots that should use the service.

The task service receives the transcribed task phrase and configured target. Wire-pod sends a fresh request ID for each utterance. If a write times out or the service returns a conflict, wire-pod asks the user to check the task list before retrying, because the task may already have been saved.

Only tasks for the current robot's configured target are spoken from a task-list response. Recurring tasks and completing, editing, or deleting calendar tasks are not supported by this integration.
