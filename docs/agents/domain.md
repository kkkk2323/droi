# Domain Docs

How the engineering skills consume this repository's domain documentation when exploring the codebase.

## Before exploring, read these

- **[`CONTEXT.md`](../../CONTEXT.md)** at the repo root for canonical domain vocabulary (`Daemon`, `Host`, `Gateway`, `Client`, `Pairing Token`, `Fake Daemon`, `Droi's droid`, `Key Pool`, `Workstream`, ...).
- **[`docs/adr/`](../adr/)**: read the ADRs that touch the area you are about to work in.

The `/domain-modeling` skill (used directly or alongside `/grilling`, `/triage`, and `/improve-codebase-architecture`) updates `CONTEXT.md` and records new ADRs when terms or architectural decisions settle.

## File structure

```
/
├── CONTEXT.md
└── docs/adr/
    ├── 0001-sdk-in-each-client-gateway-forwards-raw-frames.md
    └── ...
```

## Use the glossary's vocabulary

When your output names a domain concept (in an issue title, a refactor proposal, a hypothesis, a test name), use the term as defined in `CONTEXT.md`. Don't drift to synonyms the glossary explicitly avoids.

If the concept you need isn't in the glossary yet, that's a signal: either you're inventing language the project doesn't use (reconsider) or there's a real gap (note it for `/domain-modeling`).

## Flag ADR conflicts

If your output contradicts an existing ADR, surface it explicitly rather than silently overriding:

> _Contradicts ADR-0021 (Go SDK in droid-sdk-go), but worth reopening because…_
