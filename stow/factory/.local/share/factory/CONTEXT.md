# Factory Context

## Language

**Job console**: Where the operator monitors jobs and acts on them. Rex is
the job console.

**Requirements grill**: The conversation that settles and confirms what
a job should deliver. It stays in the chat that started the job.

**Decision gateway**: The automatic choice of circuit once a pull request
job's requirements are confirmed. It depends on complexity and risk, not
parallelizability.

**Short circuit**: The route for small, low-risk changes, with no independent
agent review. The PR is opened ready for review before human review is
requested.

**Long circuit**: The route for complex or risky changes. One lead owns
discovery, design, and planning. Build, independent review, and deeper
validation are required; extra specialists are used when justified. A draft
PR is opened early for mid-implementation review.

**Ready for review**: The PR has passed the circuit's required checks and
has no unresolved blockers. Factory marks it ready before asking for human
review.

**Promotion**: Moving the same job from short to long when new evidence
reveals more complexity or risk, without reopening confirmed requirements
unless scope changes.

**Paused job**: A running job whose Rex tab was explicitly closed. Its
completed work is kept, and reopening the tab resumes the job.

**Feedback**: PR comments or a note the operator explicitly sends to a job.
If the job is running, the feedback waits for its next safe checkpoint.
