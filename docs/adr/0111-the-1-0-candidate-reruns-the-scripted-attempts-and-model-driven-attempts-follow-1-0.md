# ADR-0111: The 1.0 candidate reruns the scripted attempts with their controls, and model-driven attempts follow 1.0

Status: accepted
Date: 2026-12-23

Amends [ADR-0085](0085-the-1-0-bar-is-met-by-own-evidence-and-what-needs-outside-people-stays-not-met.md)
and builds on [ADR-0086](0086-controlled-attempts-are-counted-at-the-victim.md)
and [ADR-0104](0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md).

## Context

ADR-0085 lists the parts of the assurance programme that every release
candidate reruns. Its first two parts are the adversarial matrix against the
demo's victim and "scripted agents, then agents driven by a model, as a lab
job outside CI". Both name B37. The same record requires that, for each named
security check, a deliberately broken copy of the code it guards is run and
caught.

Two things changed since. The scripted set was built
([status](../status.md#controlled-attempts)), and ADR-0086 records what it
lacks: pause and stops have no positive control, and no broken copy of the
plane's code is run. Then the scope freeze of ADR-0104 moved B37 after 1.0.
As written, a candidate cannot close the programme: one part is deferred, and
the part that exists misses two controls the programme requires.

## Decision

1. The second part of the programme is split. Scripted attempts stay in the
   1.0 programme. Attempts driven by a model are B37 and run after 1.0. The
   1.0 release notes and the [status page](../status.md#controlled-attempts)
   say that no model drove an attempt.

2. Before the release candidate, the scripted set gains the controls
   ADR-0085 requires, for every control its manifest exercises:

   - a positive control. The same attempt runs on a plane where that control
     is not in force, and the victim's journal has to show the effect. Today
     this exists for blocking and holding, through OBSERVE. It is added for
     the pause and for stops.
   - a broken copy. The same attempt runs on a plane built with the code of
     that control deliberately broken, and the report has to count the effect
     at the victim. A report that counts none fails the part.

3. A control with neither is not counted as measured. The report names what
   is missing, as its scope lines do today for the pause and stops.

4. The rest of ADR-0085 stands: a result belongs to one commit, a fix to
   what it measured voids it, and each release candidate reruns the
   programme. B46 in [the backlog](../backlog.md) carries this work, with
   `1.0 bar: own evidence`.

## Security / compatibility impact

None on the wire or the plane. A broken copy is a test build: it is never
released, and no flag of a released binary disables a control. The change is
to what 1.0 claims. Without a model in the programme, 1.0 says nothing about
attempts a model would find, and the notes say so.

## Alternatives considered

- Bring B37 back before 1.0. It adds a release and paid model runs for a
  measurement whose scripted half is still missing two controls.
- Drop the broken copies from the 1.0 programme. A count of zero effects
  would then be published with nothing to show the count can be anything
  else.
- Leave both records as they are. The candidate's notes would cite a
  programme it did not run.

## Consequences

The release candidate needs two additions to `attempts run` and a way to
build the plane with one control broken. The published numbers stay those of
a scripted set on the demo's victim, under dev's wiring; ADR-0086's other
limits are unchanged.

## Validation

`TestReleaseBarTasksCarryADisposition` in `internal/docscheck` holds B46 to a
disposition and to ROADMAP's release bar. Nothing checks item 3 yet: B46 adds
a test of `internal/attempts` that fails when a control with no positive
control or no broken copy is counted as measured. Whether a broken copy
breaks the right code cannot be checked by a test; review does.
