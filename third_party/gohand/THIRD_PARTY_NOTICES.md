# Third-party notices

## Microsoft Freehand

GoHand is a derived work: a Go reimplementation of the runtime of Freehand
(https://github.com/microsoft/FreeHand, pinned at commit `67a9683`), whose behaviour, prompts, tables and test
vectors it reproduces. Freehand is licensed under the MIT License, Copyright (c) Microsoft Corporation; the license
text is in [LICENSE](LICENSE). GoHand is not affiliated with or endorsed by Microsoft.

## Go dependencies

None. GoHand builds with the Go standard library only (`go.mod` lists no requirements).

## Benchmark tooling (not part of the binary)

The `bench/` and `parity/` tooling uses, at development time only, Harbor, Terminal-Bench datasets, pytest and the
Python packages Freehand's runtime tests need; each is under its own license and is not redistributed here.
