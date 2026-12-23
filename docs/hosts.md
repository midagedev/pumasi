# The owner's side: `host.yaml`

(Which repositories may go to which hosts is on the other side, in `config.yaml` at the hub: [README](../README.md#set-up).)

What a machine has, who comes before pumasi on it, and how much pumasi may take. On the host, `~/.local/share/pumasi/host.yaml`. Optional. It is read again when it changes; commands cannot write to it. While it has a mistake the host takes nothing, and `pumasi hosts` says what is wrong.

```yaml
# Nothing starts while someone outside pumasi has the machine.
always:
  wait_locks: [/var/lock/bench.lock]      # a flock is on it
  wait_files: ["/var/lock/*-hold"]        # it exists
  wait_cmd: /opt/bench/who.sh             # bash; what it prints is in use, nothing = free, a failure = busy
  quiet: 60s                              # and it stays free this long after it was busy

# While always is busy, commands that already run are stopped (SIGSTOP), and go on after.
pause: true

# A file that is there while commands run, for others who look. {until} is 20 minutes ahead and moves on.
hold:
  file: /var/lock/builds.hold
  text: "owner=pumasi since={since} until={until}"

# Things of which there are only so many: pumasi run --use gpu
resources:
  gpu:
    locks: [/var/lock/gpu0.lock]          # taken with flock while the command runs, so that others see it
    env: {CUDA_VISIBLE_DEVICES: "0"}
  licence:
    count: 3

# Taken besides, by pumasi run --exclusive
exclusive:
  locks: [/var/lock/bench.lock]

# For every command. LANG is C.UTF-8 on Linux unless it is set here
env: {MODELS: /data/models}
profile: ~/toolchain-env.sh               # a bash file; what it exports is set
write: [~/results]                        # more of the home that commands may write to; it must exist
max_mem: 64G                              # ends a command that uses more, unless it said --mem
nice: 10                                  # of every command
max_cpus: 16                              # the most cores one command gets (Linux with systemd); cargo counts these as all there are
min_free: 300G                            # below this much free disk: no new checkout, and old ones go, down to one
# open_home: true                         # no home protection at all
```

`hold`: a file of someone else's by that name is waited for, unless its `until=` is past. pumasi puts its own up, looks at `always` once more and gives way if something came up meanwhile.

`pause` leaves alone what someone may wait for: a command with `--use` or `--exclusive`, and on Linux one that has a lock file of this `host.yaml`, cargo's download lock or a GPU open. A clock goes on in the pause: `timeout 900 cargo test` can run out in it, and stderr then has pumasi's `paused` line before it. A command finds in `$PUMASI_TIMEOUT` a program that takes `[-k SECS] SECS COMMAND...` and ends like `timeout`, but does not count a pause; in a script that also runs elsewhere: `"${PUMASI_TIMEOUT:-timeout}" -k 10 900 cargo test`.

**A script that takes the lock itself** must not find it taken by pumasi: it would wait for the command it is in. Name such a lock under `wait_locks`, not `locks`:

```yaml
resources:
  gpu:
    wait_locks: [/var/lock/gpu0.lock]     # free when the command starts; the command takes it
```

The same goes for `exclusive`. If it also writes files beside its locks in the home, name the directory under `write`.

All `locks` and `wait_locks` are flock(2) locks, as util-linux `flock` takes. `lockf`/`fcntl` locks are not seen.

**Something only this machine has**, a model or a data set: a resource with room for many. `pumasi run --use llama70b` then comes here and nowhere else. (Like every command with `--use`, it is not stopped by `pause`.)

```yaml
resources:
  llama70b:
    count: 99
    env: {MODEL: /data/llama70b.gguf}
```

## What an agent sees

```
pumasi: paused: /var/lock/bench.lock is locked by pid 6664 (python bench.py)
pumasi: waiting: box: gpu is in use: r-16b68a55025f (gates: bash gate.sh) for 4m10s, usually 5m40s
pumasi: waiting: box: /var/lock/bench.lock is locked by pid 6664 (python bench.py), seen for 2m0s
```

A line comes when the reason changes and at least once a minute.
