# Why recheck a change at review time?

For S1.21.1, a successful turn identifies a proposed change, not continuing permission to read the author's workspace.
The author's workspace can change and the operator can revoke a grant before review.
[Review admission](../../runtime/handoff.go) checks the source runner, project, branch and current grants. A later turn invalidates the original reference.
Manager captures the source again and compares the change ID before staging the disposable review.

[The native handoff test](../../tests/native_test.go) removes each reciprocal grant in turn and checks that Manager declines the handoff before starting the reviewer.
A matching change ID says nothing about whether the proposed behavior is correct. Check the candidate independently.
