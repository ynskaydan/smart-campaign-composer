# ai-sessions

These are my raw Claude Code exports (`/export`). I only redacted personal
data: local paths and session IDs. Each redaction is marked `[redacted: ...]`.
I did not trim or edit anything else.

---

## 01-discovery-and-decisions.txt

In this session I wrote no code. I used Claude as a sparring partner for the
architecture. I asked for options, made the decisions myself, asked Claude to
attack them, and verified every claim I was not sure about. The output is
DECISIONS.md.

How it went:
  I asked Claude to list the ambiguities, the risks and 2–3 alternatives for the queue and the segment
  validation. 
- **I decided, then asked for criticism** I wrote my first
  decisions with a one-line reason each and asked Claude to criticize, not
  approve. It found real problems:
  - D-07 and D-08 contradicted each other. A duplicate rejected with a 4xx
    would show as a false failure.
  - My claim that a token bucket does not burst was wrong for a large burst
    size.
  - Holding the row lock during the HTTP call would exhaust the connection
    pool. This led to lease + reaper.
- **I did not accept claims without a source** 
  I asked Claude to check its claims against the live docs and the SDK source. The
  check showed that current models reject a forced tool_choice with a 400.
  Claude had missed this in its review. I switched to structured
  outputs.
- **Where I corrected Claude** 
  The revised retry policy still gave up after about 1 minute, so a 2-minute outage would fail
  messages. Lease + reaper had no fencing, so a stale worker could overwrite
  a newer status. Claude confirmed both and recorded them as its misses.
- **A gap found while applying a decision** 
  When Claude applied lease_version, it found that a reaper release did not change the
  version. I chose one rule for all cases: lease_version increments on every
  ownership change.
