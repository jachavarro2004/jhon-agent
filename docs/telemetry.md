# Telemetry

`jhon telemetry` shows recorded hook decisions, durations and other Jhon events. Use `jhon telemetry --json` for the data behind the dashboard's Telemetry view. Recording is opt-in (`integrations.telemetry`); `JHON_TELEMETRY=off` disables new records, not reading history.

## Provisional allows

A gating hook can hand off its telemetry before the watchdog is disarmed and before the runtime receives its answer. If the watch is still armed when the record is handed off, a recorded allow keeps `jhon.decision: "allow"` and adds `jhon.decision.status: "provisional"`. A provisional allow may have been delivered; the record cannot confirm that. Non-gating hooks and hooks that have already disarmed do not get this marker. Denies, asks and context keep their usual meaning and counts.

The text summary and dashboard distinguish provisional allows from other allows. In JSON, each hook's `provisional_allow` is omitted when zero. These records are excluded from `allow` but still contribute to the hook's `count`, duration percentiles and overall event totals. The dashboard's refusal share uses all hook records as its denominator.

No historical record is rewritten or reclassified. An unmarked `allow`, including a historical one, does not prove the runtime got the answer or the tool ran. An absent record proves neither acceptance nor refusal. This is an accounting change only: it adds no runtime receipt and does not change permissions, deadlines or opt-out behavior. Pi uses the same engine path for guard records; its own sub-agent and compaction events are unchanged.
