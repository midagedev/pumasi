# Security

Please report a hole in private: *Security → Report a vulnerability* on GitHub, not an issue. One person looks after pumasi, so an answer may take some days. Only the latest version gets fixes.

What matters most:

- somebody on the network without an invite who can join, take a host's place, read a working tree, or run a command
- a host that can write to the machine you work at outside the `--get` files, or read a repository that was not sent to it
- a repository that `config.yaml` keeps here and that is sent all the same
- an invite that works twice, or after its hour

Not a hole by itself:

- **A command can do on a host nearly all that its user can.** The home protection stops accidents, not malice ([README](README.md#safety)).
- **A host sees the trees it is sent**, and keeps them until its checkouts are swept.
- **Any program of your own user can use the hub.** Its socket is open to you, and so to what you run.
