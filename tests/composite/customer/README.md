# Customer gateway fixture

This project deliberately maintains its own c1 manifest and WASI exports.
Keep it independent of CLI scaffolding so changes to generated templates cannot
silently change gateway integration coverage.

From the repository root, run `scripts/build-composite-fixture.sh /tmp/customer.vmcp`.
The script builds in a temporary directory and checks both resolved contracts.
See [Composite REST](../../../docs/Composite-REST.md) for manual steps.

When upgrading, change the CLI pin in the script and the SDK requirement in
this module independently. Run `GOWORK=off go mod tidy` here after SDK changes.
