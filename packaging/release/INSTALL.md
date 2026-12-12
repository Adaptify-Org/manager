# Install Manager

From this directory, copy the executable to your account and add it to
the current shell's search path. Check for an existing `manager` before
replacing it.

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 ./manager "$HOME/.local/bin/manager"
export PATH="$HOME/.local/bin:$PATH"
manager --version
```

Keep the `export PATH` line in your shell profile if that directory is
missing in new terminals. Manager needs only the executable at runtime.

## Run the sample

```sh
cd examples/team
manager plan
manager up
manager ps
manager down
```

The local echo worker needs no model key. The sample registers three
Actors and starts two Processes. Run `manager down` in the same project
before removing the executable. Manager keeps registrations and history
in its state directory, which defaults to `~/.manager`.
