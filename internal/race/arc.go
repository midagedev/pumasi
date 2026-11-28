package race

// The three ways teams run self-hosted runners, on the same four hosts and
// the same stream: default runners (actions/runner installed as a service,
// one per machine or several hand-sized per machine), Actions Runner
// Controller (ARC) runner scale sets on a k3s cluster of the Linux hosts with
// the Mac on default runners beside it, and pumasi.
//
// What would make each claim true, written before the runs (seeds 1-10, the
// paces 35-55s, 25-40s and 15-25s, the drift cases of DriftTable):
//
//  1. "pumasi waits less than default runners." True at a pace only if
//     pumasi's p90 and max wait are both lower than those of the one runner
//     per machine and of the several runners per machine sized to the largest
//     job (fixed). Against the setups tuned with the stream known in advance
//     (fixed-per-class, fixed-split) it is not claimed; their numbers are shown.
//  2. "pumasi waits less than ARC when nothing changes." True at a pace only
//     if pumasi's p90 and max are both lower than ARC's with requests tuned
//     from the same knowledge fixed-per-class gets, scaling from zero, pods
//     coming up as pumasi's runners do. Where ARC is lower on any of median,
//     p90 or max, that is said.
//  3. "When jobs grow after the requests were set, ARC kills jobs or
//     overflows hosts, and pumasi does neither." True only if, with requests
//     tuned before the change: ARC with memory limit = request has jobs
//     OOMKilled and minutes lost in a drift case; ARC without a limit has
//     seconds over some host's memory in a drift case; and pumasi has no job
//     killed and no second over a host's memory in every drift case.
//  4. "The Mac cannot join k3s, so its jobs run on default runners beside
//     the cluster." True if no macOS job lands on a k3s node in any run, and
//     every macOS job runs on the Mac's default runners. Whether the Mac's
//     jobs wait less on pumasi is claimed only if their p90 is lower there.
//  5. "k3s costs memory and cpu on every node." True by the cited figures;
//     the waits are shown with and without that cost, and pumasi's own agent
//     and controller, not measured, are charged nothing.
//  6. Room held by runners with no job is shown for all three, with one
//     definition: the room a runner reserves while it has no job (a default
//     runner's slot, a scheduled pod's requests, a pumasi runner's estimate).
//     If pumasi holds more, that is said.
