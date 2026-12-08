package mcp

func operationTools() []tool {
	str := object{"type": "string"}
	boolean := object{"type": "boolean"}
	integer := object{"type": "integer", "minimum": 0}
	target := record(object{"target": str, "key": str}, "target")
	id := record(object{"id": str}, "id")
	controlled := record(object{"id": str, "controller": str}, "id")
	mode := enumeration("read-only", "isolated")
	session := record(object{"target": str, "mode": mode, "install_if_missing": boolean, "sign_in": boolean, "key": str}, "target")
	events := record(object{"id": str, "after": integer, "wait_ms": integer, "limit": integer}, "id")
	retry := record(object{"id": str, "prompt": str, "key": str, "controller": str}, "id", "prompt", "key")
	fields := object{"key": str, "target": str, "install_if_missing": boolean, "sign_in": boolean, "sso": boolean}
	return []tool{
		{"harness_list", "harness", "list", "List installed and missing native CLIs, authentication, model readiness, and capabilities.", record(object{}), false, true},
		{"harness_doctor", "harness", "doctor", "Check the selected native harness profile.", target, false, true},
		{"harness_install", "harness", "install", "Install the named native CLI from its verified release on explicit request.", target, true, true},
		{"harness_login", "harness", "login", "Begin native sign-in on explicit request. The initiating user completes vendor consent.", record(object{"target": str, "sso": boolean, "key": str}, "target"), true, true},
		{"harness_ensure", "harness", "ensure", "Check readiness, with expressly requested installation and sign-in.", record(fields, "target"), true, true},
		{"harness_operation", "harness", "operation", "Read the redacted progress of a workspace onboarding operation.", id, false, false},
		{"harness_cancel", "harness", "cancel", "Cancel the workspace onboarding operation.", id, true, false},
		{"harness_profiles", "harness", "profiles", "Read global or exact-workspace native harness profiles.", record(object{"scope": enumeration("global", "workspace")}), false, false},
		{"harness_set_profile", "harness", "set-profile", "Validate and save a native harness alias against its current revision.", record(object{"target": str, "scope": enumeration("global", "workspace"), "revision": str, "profile": record(object{"kind": enumeration("codex", "claude", "antigravity", "copilot", "pi"), "description": str, "model": str, "executable": str, "profile_dir": str}, "kind")}, "target", "revision", "profile"), true, false},
		{"harness_reset_profile", "harness", "reset-profile", "Restore inheritance for one native harness profile.", record(object{"target": str, "scope": enumeration("global", "workspace"), "revision": str}, "target", "revision"), true, false},
		{"session_start", "session", "start", "Start a reconnectable native harness session in this workspace.", session, true, true},
		{"session_list", "session", "list", "List the native sessions for this workspace.", record(object{}), false, false},
		{"session_get", "session", "get", "Read one native session and its current turn.", id, false, false},
		{"session_send", "session", "send", "Submit a prompt to the specified native session.", record(object{"id": str, "prompt": str, "key": str, "controller": str}, "id", "prompt"), true, true},
		{"session_diff", "session", "diff", "Read a bounded diff against the isolated session’s original workspace snapshot.", id, false, false},
		{"session_retry", "session", "retry", "Retry a failed turn by child turn ID with its original prompt and a new idempotency key.", retry, true, true},
		{"fanout_retry", "fanout", "retry", "Retry one named failed child without repeating successful siblings. Supply the failed child turn ID.", retry, true, true},
		{"session_events", "session", "events", "Read one bounded page of sequenced native session events, with optional long polling.", events, false, false},
		{"session_claim", "session", "claim", "Acquire the exclusive control lease for a native session.", id, true, false},
		{"session_release", "session", "release", "Release the control lease for observers or another controller.", controlled, true, false},
		{"session_approve", "session", "approve", "Relay the user's answer to a specific pending native tool approval.", record(object{"id": str, "controller": str, "approval": str, "allow": boolean}, "id", "controller", "approval", "allow"), true, false},
		{"session_interrupt", "session", "interrupt", "Interrupt one in-flight native turn.", controlled, true, false},
		{"session_stop", "session", "stop", "Stop one owned native session.", controlled, true, false},
		{"fanout_run", "fanout", "run", "Submit the same prompt once per explicitly named native target and return a group ID.", record(object{"targets": array(str, 8), "prompt": str, "mode": mode, "install_if_missing": boolean, "sign_in": boolean, "key": str}, "targets", "prompt"), true, true},
		{"fanout_synthesize", "fanout", "synthesize", "Ask one named native harness to synthesize the available results from a completed group.", record(object{"id": str, "target": str, "prompt": str, "key": str}, "id", "target", "prompt", "key"), true, true},
		{"fanout_share", "fanout", "share", "On explicit request, send only this group’s target and status summary to a named Agent Bus room.", record(object{"id": str, "room": str}, "id", "room"), true, true},
		{"fanout_events", "fanout", "events", "Read labeled events from the selected fan-out group.", events, false, false},
		{"fanout_results", "fanout", "results", "Return each requested harness's status, final answer and observed usage.", id, false, false},
		{"get_stats", "stats", "get", "Read aggregated routing statistics for the MCP launch directory.", record(object{"since": str, "until": str, "harness": str, "tier": str, "stage": str, "status": object{"type": "integer", "minimum": 100, "maximum": 599}}), false, false},
		{"get_traces", "stats", "traces", "Page through the workspace's routing traces.", record(object{"since": str, "until": str, "harness": str, "tier": str, "stage": str, "status": object{"type": "integer", "minimum": 100, "maximum": 599}, "after": str, "limit": integer}), false, false},
		{"list_jobs", "jobs", "list", "List workspace image jobs with a bounded cursor.", record(object{"after": str, "limit": integer}), false, false},
		{"get_job", "jobs", "get", "Read the status of an image job in this workspace.", id, false, false},
		{"cancel_job", "jobs", "cancel", "Cancel a queued or running image job.", id, true, false},
		{"retry_job", "jobs", "retry", "Retry a failed or canceled job using the original prompt and a new request key.", record(object{"id": str, "key": str, "prompt": str}, "id", "key", "prompt"), true, false},
	}
}
