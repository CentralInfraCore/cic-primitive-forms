# Finding: the Go and Rust readers disagree on U+FFFE and U+FFFF

Status: **open finding, no change made.** Found 2026-12-02 through the failing `FuzzCanonical` on PR #175 (p1-proof run 46533486159).
The historic `Parse` contract is not touched by this document; changing it needs its own review (see "What is not decided").

## Measured (Forms `main` `c183e76`; Go 1.26.9, Rust stable; probes were run from tests that are not committed)

A literal U+FFFE or U+FFFF, in any of five positions (plain scalar, double-quoted scalar, single-quoted scalar, a mapping key, a comment):

| Reader | Result |
|---|---|
| Go `Parse` | refused in every position: `YAML_SYNTAX`, `yaml: control characters are not allowed` (the text comes from the YAML library) |
| Rust `parse` | **accepted** in every position |

Neighbours, for scale: a literal U+FFFD is accepted by both. The written escape sequence for U+FFFE or U+FFFF inside a double-quoted
scalar (backslash, `u`, then `FFFE` or `FFFF`) is accepted by both, and reads as the one character. An escape for U+0001 is accepted by Go
as well, so the readers' refusal is about the character written literally, not about its value.

## Which behaviour is right: the grammar, not either implementation

- YAML 1.2.2, production `c-printable` (the characters a stream may contain written literally): `#x9 | #xA | #xD | [#x20-#x7E] | #x85 | [#xA0-#xD7FF] | [#xE000-#xFFFD] | [#x10000-#x10FFFF]`. U+FFFE and U+FFFF lie outside it, so a literal one is not valid YAML 1.2 text. The Go library follows this; the Rust reader does not.
- The Forms contract (`docs/P1-SUPPORTED-SUBSET.md`, "Inputs the readers do not agree are YAML") already states the principle: an input the two readers do not agree is YAML is refused **in both languages** by the pre-parse scan, before either library is asked. Its list names control characters, tabs, a byte order mark inside the text, directives and document markers; the two noncharacters are not on the list, and they are exactly such an input.

So the intended behaviour follows from both sources: a literal U+FFFE or U+FFFF is refused by both readers. Today only Go does.

## Consequence already handled

`Emit` (not `Parse`) is fixed on PR #175: both emitters now write these two characters as escapes, and the Rust emitter no longer leaves a string that holds one as a plain scalar. An emitted document therefore reads again in both languages, and `FuzzCanonical` no longer fails on it. That fix does not touch `Parse` and does not close this finding: a hand-written document with a literal character still parses in Rust and not in Go.

## What is not decided (owner review required)

1. The error code for the refusal in Rust. Option A: the same as Go today, `YAML_SYNTAX`. Option B: add the two characters to the pre-parse scan of both languages and report `UNSUPPORTED_SYNTAX`, like the other inputs on the list (this changes Go's code for them from `YAML_SYNTAX` to `UNSUPPORTED_SYNTAX`).
2. Whether the change is a correction of the historic `Parse` contract (the accepted set of the Rust reader shrinks) or is recorded as a known divergence until a contract version change. Either way the corpus needs vectors for the five positions, the neighbour U+FFFD and the escape, and `docs/P1-SUPPORTED-SUBSET.md` the amended list.
3. Whether any stored or signed Forms input could contain a literal one. Not measured here; the Rust-accepted set is the only place it could exist.

## Not claimed

The Go behaviour comes from the YAML library and was measured, not read from its source. No measurement of other consumers of the Rust reader was made.
