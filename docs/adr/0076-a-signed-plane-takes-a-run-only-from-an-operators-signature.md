# ADR-0076: A signed plane takes a run only from an operator's signature

Status: accepted
Date: 2026-11-06

Amends [ADR-0034](0034-a-run-the-operator-opens-has-an-identity-of-its-own.md)
under the signed authority of
[ADR-0073](0073-an-approval-counts-only-as-the-plane-judges-it.md), over the
roster of [ADR-0071](0071-operators-are-named-by-a-signed-roster.md), as
[ADR-0075](0075-a-signed-plane-takes-a-pause-only-from-an-operators-signature.md)
does for the pause.

Amended by [ADR-0078](0078-a-restore-only-raises.md): a restore carries the
close of every run the backup or `records/` names into `state/`.

Amended by [ADR-0079](0079-a-signed-plane-admits-a-child-only-if-it-saw-it-before-its-parents-close.md): `state/` also
holds an empty `<id>.seen` for each child the plane admitted, and a child
without one is refused once its parent's close is carried.

Amended on 2026-12-24, below: a closed record nobody could judge is held as a
close in doubt.

Amended on 2026-12-28, below: a doubt keeps its record, and the callers of
one closed record share one judging.

## Context

Under ADR-0034 write access to the runs directory is the authority to open
and to close a run, and the plane's own account owns that directory. Under
`approvals.authority: signed` that account could open a run, reopen a closed
one or move a run under another root by writing a file. A signature stops a
forged record; it does not stop the open record being put back after the
close that replaced it.

## Decision

- Under `signed` `runs.dir` is a signed layout: `records/`, the operators'
  account's, which the plane only reads, and `state/`, the plane's, which no
  operator command writes. The plane refuses an unsigned directory, refuses
  to start when its account may write `records/` or a directory on its path,
  and refuses a `records/` or a record its own account owns, as ADR-0075
  refuses such a pause file.
- A record there is version `3.0`: a DSSE envelope of
  `application/vnd.agent-run-record+json` (`operators.ActRun`, level
  `operate`) over a canonical body holding every member of a `2.0` record,
  the signing key and the absolute path, links resolved, of the `records/`
  it was signed for, which binds it to one path. A copy between two paths
  counts in neither; planes that use one path on two hosts must differ in
  tenant or project, or a copy between them counts. A close is a signed
  record too, which replaces the open one.
- A record counts only once it names the plane's own `records/`, its run is
  of the plane's tenant and project, and the authenticator and the
  authorizer take it. Any other record, a `2.0` one included, refuses the
  calls it would cover as `unreadable`, counted by cause.
- The replay of an open record after its close is held by the close carried
  into `state/`, not by a floor: when the plane takes a closed record, at a
  call or at its start, it writes the run's close there, and an open record
  of a run whose close it holds is refused as closed. A close bound to this
  directory and signed by a roster operator key is carried even once its
  signer may no longer operate there. A close the plane cannot write is held
  in its memory and written at its next signed resolve of any run, its
  start or its stop, whichever finds `state/` writable; holding 64, it
  refuses every signed resolve. A start that cannot carry a close refuses,
  naming the run. `/healthz` counts each failed write as `carry_failed`
  under `runs.signed`.
- The plane makes a root's state and then its lock in `state/` at the root's
  first admitted call; a missing state reads as the start only while its
  lock is missing too, and blocks the root's calls after.
- `runs open` and `runs close` with `--key`, `--roster` and `--root-key`
  sign; they verify any record they sign over, a parent's or the one a close
  replaces, against the roster, the plane's tenant and project (`runs close`
  takes them as `--tenant` and `--project`) and the directory, refuse one
  that fails naming why, verify the record they write, and say on standard
  error what they signed. Without `--key` they refuse a signed layout.
- `supervise` and `react` read a signed layout as the operator does and take
  each record only through the roster judge their `--roster`, `--root-key`,
  `--tenant` and `--project` make; without all four they refuse it, naming
  them. A refused record is no run fact: it refuses `supervise`'s input and
  stops `react`'s pass, naming the record.

## Security / compatibility impact

Breaking under `signed`: an unsigned runs directory refuses the start, so the
runs are opened again into a new, empty directory. Nothing changes under
`memory` or `directory`. `state/` is the plane's to write, so its own account
can still remove a carried close, and remove a root's state together with its
lock, which the next call makes again clean; with both it can undo a close and
what the run took in. A close the plane neither resolved nor found at its
start can be undone by whoever may write `records/`. A close `state/` did
not take protects only the plane that read it: another plane sharing
`runs.dir` takes the open record put back, and so does this one restarted
after a crash before the write. `supervise` and `react`
read `records/` without `state/`, so they do not see a carried close. Records are
group-readable, so the plane's account belongs to the records' group.

Amended in 0.17: a command that judges with `--roster` and `--root-key` has
no roster floor, so its judgement is a pre-check, and the plane's, with its
floored roster, is the one that counts. Each says on standard error, before
it signs or lists, the roster id, serial and expiry it judged with.

## Alternatives considered

- A serial floor over the directory: records are written one run at a time,
  so no single serial orders them, and a floor per run is the carried close.
- The operator command writing the close into `state/`: it would need write
  access to the plane's own state.

## Consequences

`runs prune` removes records only, and
the plane's state of a pruned tree stays in `state/`.

## Validation

`internal/runs` tests each refusal, the replay after a close seen at a call
and at a start, a close whose signer lost `operate`, a state removed after
its first call, a record copied from another directory, the operator's
judged reads, and prune over the split; `internal/runs/signedruns` tests both judges against one roster;
`cmd/guardana-control` tests the signed commands and a close over a record of
a key the roster lacks, another tenant, project or directory, or unsigned,
and `supervise` and `react` over a record of a key the roster lacks or of
another directory;
`cmd/guardana-gateway` tests the start refusals, the carry across a restart
and doctor's counts.

## Amendment: a start reads a bounded number of records

A start reads at most 65,536 records of `records/` to carry their closes,
and `doctor` reads no more. A signed plane whose `records/` holds more
refuses to start, and `doctor` fails, naming the way out: a close past the
bound would go uncarried, and the open record of that run, put back, would
be taken. `guardana-control runs prune` archives the expired trees, which
brings `records/` under the bound; a directory holding more runs that have
not expired than the bound cannot start until enough of them expire.
**Breaking** under `signed`, for a plane with more records than the bound;
it used to log the cut and serve. `internal/runs` tests the refusal at the
bound and the prune that ends it; `cmd/guardana-gateway` tests the start
and doctor's line.

## Amendment: a close nobody could judge is held in doubt

Dated 2026-12-24, in 0.24. The decision above says what the plane does with
a closed record it takes. It did not say what happens to one read while the
operator ports give no answer: the record was refused as `unreadable`, no
close was written, and the run's open record, put back, was taken at the
next call.

- Both judges authenticate a record before they compare its tenant and
  project, so a record of another tenant or project costs a lookup. While
  the ports give no answer it is refused for its scope, said to be unproven,
  and raises no doubt.
- A record that says closed and finds a place is judged once for all its
  callers under a context its first caller cannot end. One that finds no
  place is refused as `unreadable` without being judged.
- At a call, a closed record the ports could not answer for is refused as
  `unreadable` and its run's close is held in doubt, in the plane's memory
  and never in `state/`: `state/` keeps only a close an operator's signature
  made, and writing this one would let whoever writes `records/` close a run
  for good while the authority is away. The walk over a child's ancestors
  holds a closed ancestor the same way.
- While a run's close is in doubt, its open record and every child the plane
  never admitted below it are refused as closed. The plane carries a closed
  record it takes of that run, or one that fails only because its signer
  may not operate there, and the doubt ends. A record proven forged ends
  only the doubt it raised. When a doubt's record has a signer the roster
  does not name, the run stays refused until the plane takes a closed
  record of it or restarts. An open record never ends a doubt, since it may
  be the one put back.
- An open record is checked against the doubt, then the closes held
  unwritten, then `state/`. A close moves that way, each step written before
  the last is undone, so one that moves meanwhile is met at one of them.
- A start asks the ports about records of other tenants and projects too.
  After the first record without an answer it asks about no more. If a
  closed record of the plane's own tenant and project is among those left
  without an answer, it refuses the start, naming the run, unless `state/`
  already holds that run's close. A close in `state/` that cannot be read
  refuses the start too.
- The closes in doubt and the closed records under judgement count toward
  the same bound of 64 as the closes held unwritten. At the bound the plane
  makes one pass over the doubts unless one is under way. The pass ends at
  the first record without an answer, at five seconds or at the plane's
  stop. With 64 closes still held unwritten or in doubt the plane refuses
  every signed resolve. With 64 held unwritten or in doubt and under
  judgement together it refuses a further closed record as `unreadable`.
- `/healthz` shows under `runs.signed` `closes_in_doubt`, each close the
  plane came to hold in doubt, `closes_in_doubt_now`, those it holds still,
  `refused_close_in_doubt`, each call refused for one, and
  `closes_signer_unknown_now`, the runs still refused because a close once
  in doubt has a signer the roster does not name.

Limits, stated and not closed in 0.24:

- At its stop the plane asks once more, for at most five seconds. If a
  doubt or a run whose signer the roster does not name remains, the stop
  returns an error saying how many and naming the runs, at most 64 of each
  kind. A restart loses every doubt left. A put-back between two starts is
  then taken, as is one after any close `state/` did not take.
- Whoever may write `records/` can, while the ports give no answer, put a
  forged closed record over a run. At a later call that meets the run or a
  never admitted child, or at the bound, a pass judges the copy the plane
  kept unless another pass is under way. Once the ports answer, proof of
  the forgery ends that doubt, while a signer the roster does not name
  leaves the run refused. That account can end a run anyway by removing its
  record.
- A closed record waits for a slot at a busy operator port within the port
  timeout. If the time runs out without an answer, the close is held in
  doubt.
- The bound can fill with 64 different closed records of one run, and
  `closes_in_doubt_now` shows how many closes the plane holds in doubt. A
  doubt keeps the record it came from and is settled from that copy even
  after `runs prune` removes the file: it is dropped once that record is
  proven forged, while a signer the roster does not name leaves the run
  refused.
- A close signed by a roster key that never held `operate` in the project
  is carried, exactly as one whose signer lost it. The key's holder needs
  write access to `records/`, and with it could remove the record.
- While a closed ancestor is being judged, its record counts toward the
  bound even if the first caller hung up. A caller waiting for that
  judgement is let go when it hangs up.

Rejected: writing the unjudged close into `state/`. It errs toward closed,
but it turns an account's write access into an operator's act that nobody
verified, and nothing in `state/` would ever undo it.

`internal/runs` tests the doubt at a call, at a start and in the ancestor
walk, the order of the three reads against a close that moves, the bound
with the second question to the ports, a doubt dropped when its closed
record is taken, and the start that goes on over a close `state/` holds.
`internal/runs/signedruns` tests both judges comparing the scope after the
signature and a pass that goes on when its caller hangs up.
`cmd/guardana-gateway` tests the counts.

## Amendment: a doubt keeps its record and one closed record takes one place

Dated 2026-12-28, in 0.25. The amendment above left a doubt to be settled
by a later read of a closed record of the run. `runs prune` could remove
the record before that read, and because a doubt kept no copy of the record
that raised it, a doubt raised by a forged record could not be dropped once
the ports answered. A place in the bound of 64 belonged to each signed
resolve under way, so 64 calls at once with one closed run's token had the
plane refuse every other signed run.

- The plane keeps the record that raised a doubt, keyed by the run id and
  the SHA-256 of the file. It judges the copy it kept, so it carries a
  genuine close even after `runs prune` removes the record. This replaces
  the plan to stop counting a doubt once its record is gone.
- At the next call that meets the run or a child the plane never admitted
  below it, and at the bound, the plane makes a pass over the doubts unless
  one is under way. Only one pass runs at a time. A caller that hangs up
  does not end it. Five seconds, the first record the ports cannot answer
  for or the plane's stop ends it. What it settled stays settled.
- A record is proven forged when the roster names the key the record names
  and the signature is not that key's. The plane drops only the doubt that
  record raised, never one a genuine record of the same run raised.
- When a doubt's record has a signer the roster does not name, that close
  cannot be told from one by an operator who left the roster since. The run
  stays refused until a closed record of it is taken or the plane restarts,
  and takes no room in the 64.
- The roster contract stays. A close by a key the roster does not name ends
  no run, and a close by an operator who has since left the roster, which
  no plane carried into `state/` before that, does not hold past a restart.
  A close by such a key first read while the ports answer ends no run.
  After a restart a record once in doubt is judged afresh.
- Both judges authenticate before they compare the scope. A record of
  another tenant or project costs a lookup. While the ports give no answer
  it is refused for its scope, said to be unproven, and raises no doubt.
  A start authenticates foreign records too. After the first record without
  an answer it asks the ports about no more. If a closed record of the
  plane's own tenant and project is among those left without an answer, it
  refuses the start unless `state/` holds its close.
- One distinct closed record under judgement takes one place, by run id
  and file digest. All its callers share one judging. The first caller
  cannot end it by hanging up. A caller waiting for it is let go when it
  hangs up. Only a refusal is shared.
- The close counts from the time the record takes a place. While it is
  judged, the run's open record and a child the plane never admitted below
  it are refused as closed. A genuine close is carried whoever presents it,
  though a caller whose identity is not the run's is told only `identity`.
  The plane carries an ancestor's genuine close before it checks the tree,
  and the child is still refused even in a broken tree.
- The closes held unwritten or in doubt and the closed records under
  judgement count toward the same bound of 64. Open runs take no place and
  are refused only when 64 closes are held unwritten or in doubt. When
  those held and those under judgement reach 64 together, a further closed
  record is refused as `unreadable` and that call does not take its close.
- A closed record waits for an operator-port slot within the port timeout.
  Such calls hold at most half a port's slots, so they alone never keep
  approvals, the pause file, the stop list or an open record from the ports.
- `/healthz` shows under `runs.signed` `closes_signer_unknown_now`, the
  runs refused at this moment because a close once in doubt has a signer
  the roster does not name. The schema stays `3`.
- At its stop the plane ends any pass under way and makes its own pass,
  for at most five seconds. If a doubt or a run whose signer the roster
  does not name remains, the stop returns an error saying how many and
  naming the runs, at most 64 of each kind. The gateway's shutdown reports
  a failure.

Limits, stated and not closed in 0.25:

- A restart forgets every doubt. A close in doubt the ports never judged
  before the plane stopped is lost with it. When a close once in doubt
  leaves a run refused because its signer left the roster, and that
  operator returns to the roster, the run stays refused, but its close is
  not written until its closed record is read again. If the plane restarts
  first with the open record in place, the run resolves.
- Whoever may write `records/` while the ports give no answer can, with a
  record signed by a key in no roster, keep the runs it names refused, as
  that account can by removing their records. The plane keeps at most
  65,536 such runs. Past that it refuses every open signed record until it
  restarts.
- With 64 distinct closed records under judgement a further close is
  refused as `unreadable` and not remembered. Its open record, put back,
  resolves even during the flood. Tokens of 64 really closed runs suffice
  to fill the places, and the put-back needs write access to `records/`.
  Differing files of one run each take a place, so one run can fill the
  bound of 64.
- Nothing limits the rate of forged records or caps the calls waiting on
  one judging. With each forged judging taking two seconds, a genuine close
  was refused for 5.9 to 7.9 seconds at 64 to 100 forged records, with no
  upper bound found.
- A closed record already in doubt, presented again, counts twice toward
  the 64, once as the doubt and once as the record under judgement. It
  counts twice while it is judged and until what the answer says of its
  close is kept, unless the doubt is settled sooner. The double count only
  refuses more.
- When closes held unwritten or in doubt and records under judgement reach
  64 together, with doubts present, an open run's call may run the settling
  pass itself, for up to five seconds. A call made while another call's
  pass is under way can be refused once as in doubt.
- The share of the slots does not limit callers that do not wait. Enough
  calls at once on open runs still keep the ports busy, and other runs are
  then refused as `unreadable`. If half a port's slots are held by lookups
  that never return, no closed record is judged through that port until one
  does, and those closes are held in doubt. A port with one slot reserves
  nothing; the gateway always uses 16.

Rejected: taking a place only after the record is read, which is small but
still counts calls and refuses children from about 72 callers; and giving
each run k places, since 64/k closed tokens starve everyone again and k is
a policy number, whereas one shared place refuses nobody. Also rejected:
answering `closed` from `state/` without judging, which changes two causes,
does nothing for forged closes and is weak alone; and sharing the answer
over an open record, which shares an allow, whereas a shared refusal grants
nothing. Also rejected: keeping callers waiting for a shared judging after
their own end, which lets hung-up calls pile up in an outage; and dropping
a doubt when the roster does not name its signer, which would let the open
record of a run closed by an operator who left resolve.

`internal/runs` tests one judging shared by a record's callers, a caller
that leaves it, the open record and a never admitted child refused while a
close is judged, a close carried whoever presents it, and an ancestor's
close carried in a broken tree. It tests 64 records under judgement beside
open runs that resolve, and 100 closes at once without an answer (64 in
doubt and 36 refused). It also tests one pass at a time, a pass ended at
five seconds or at the first record without an answer, the stop's own pass,
and the runs its error names. `internal/runs/signedruns` tests both judges
authenticating before they compare the scope, a doubt dropped on proof of
forgery without ending a genuine one, a close carried after its record was
pruned, an operator who left the roster and one named again, and a pass
that goes on when its caller hangs up. It tests callers past the slots that
raise no doubt, and a flood of up to 180 callers over one, 20 and 100
closed runs in which every other run resolves. `internal/operators` tests
that waiting callers leave half the slots.
