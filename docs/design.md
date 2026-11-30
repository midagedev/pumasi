# The design as it stands

This describes what the code does now. What was checked on real hosts is in [verified.md](verified.md), and the background research is in [research/](research/).

## The problem

These things keep happening when you spread self-hosted runners over several machines.

- GitHub puts a job on any idle runner, **whatever the load on its host**. The only handle is the number of runners.
- Jobs differ in size. One lint run and one e2e run that starts a JVM, a database and a browser each count as one runner.
- Containers and directories a job leaves behind eat into the next job's resources.
- When a machine someone works at is lent as a runner, the person and CI get in each other's way.

So: place by job size and host headroom (when there is no room, the job waits in GitHub's queue), end each runner after one job, and give no new work to a machine someone is sitting at.
Kubernetes is not required.

## Scale sets are the only handle GitHub gives

pumasi is built on GitHub's official `actions/scaleset` client. The properties of that API decide the design.

| Fact | What it means for the design |
|---|---|
| Within a scale set, GitHub gives a job to any idle runner. A given job cannot be sent to a given runner | **One scale set per class (size, OS).** It is the only way to sort jobs |
| When a job is assigned, its repo, workflow and job name arrive before any runner exists | pumasi sees what is waiting and decides how many runners to start, and where |
| A job goes to a scale set when all of its `runs-on` labels are among the scale set's labels. Labels are set when the scale set is created, and can include `self-hosted`, OS and architecture | Default labels are `[self-hosted, pumasi-<class>]`; a class's `labels` changes them |
| When a matching scale set exists, ordinary registered runners with the same labels get no jobs even when idle. Jobs don't fall through to them even when the scale set has no runners | Moving off fixed runners happens all at once, per label set. Going back means deleting the scale set (`down`) |
| There is no API to list runners. A dead runner's registration stays until deleted | **The controller keeps a runner ledger (SQLite).** It is reconciled with the agents' snapshots |
| Reporting capacity 0 hides the waiting jobs | Capacity is always reported generously, and jobs are made to wait **by not starting runners**. Only a class that says its jobs need not be visible and should flow to other runners (`overflow: true`) reports its real room |
| An assignment nobody takes is taken back after 5 minutes and comes again; after three times the messages stop | Deferred demand is kept in the ledger, and when room frees up pumasi starts runners on its own, without a message |
| GitHub refuses to delete the registration of a runner holding a job | Before removing a runner that is up, pumasi **first asks to delete its registration** (see Robustness below) |
| When a runner dies, GitHub closes its job as failed only after about 10 minutes, and does not rerun it | The agent sees runner deaths directly; reruns are done with `rerun:` |

## Parts

```
                 GitHub (scale set API)
                        │  listener (one per class)
              ┌─────────▼─────────────────┐
              │ controller                │  pumasi up
              │ classes · ledger · Decide │  listen :7411
              └───▲───────────▲───────────┘
                  │ one TLS connection each (the host dials)
          ┌───────┴───┐   ┌───┴────────┐
          │ agent     │   │ agent      │   one per host, a service of that user
          │ docker    │   │ native     │   runner = container or process
          └───────────┘   └────────────┘
```

- **controller**: takes demand through one listener per class, decides placement from the hosts' snapshots, and orders "one runner of this class on this host".
  It makes a JIT config for one runner and hands it over. The GitHub token exists only on the controller.
- **agent**: one per host. It starts and removes runners and answers with host and runner metrics. It has no GitHub credentials.
- There is one binary (`pumasi`). A host fetches the build for its OS from the controller.

## Classes and placement

A class = one scale set = a runner's OS, driver and labels. Its keys are in the table in the [guide](guide.md#classes). Size belongs to the job, not the class (see "Size" below).

Placement is a pure function `Decide(snapshot) -> Plan`, and every decision leaves a reason string (that is the wait reason).

1. **Demand**: waiting jobs per class, minus that class's runners already starting or idle. Each remaining job carries its size.
2. **Eligibility**: a host that matches the class's OS, `hosts` and `mounts`, is not closed (connection lost, quarantined, low disk, in use by a person, CPU pressure (PSI) 40% or more, memory pressure (PSI) 10% or more, closed by the host itself),
   and has `room − other classes' reserve ≥ job size`. For CPU room, see "CPU is shared" below.
3. **Ranking**: servers first, then desktops. Within the same kind, the one with more headroom.
4. **If there is no room, it does nothing.** The job waits in GitHub's queue, and after 10 minutes (`waitAlert`) it becomes an incident.
5. No idle runners are kept. A runner starts when a job comes (a few seconds to boot), and a runner that got no job is removed after 5 minutes.

There is no cap on runners per class. The only cap is the hosts' room.

### The line: the order when room is short

`Decide` puts waiting jobs in one line and gives room from the front. By default the order is arrival. When `priority` rules give a job a level (high · normal · low), the line is ordered by `first seen − level × headStart`.

- **It moves jobs up by time, not by level.** With levels as strict tiers, low jobs starve. Counting in time needs no separate aging: anyone who waits long enough is in front.
- **GitHub's handle exists only between classes.** A scale set on github.com never gets jobs to choose from: jobs arrive already assigned with `JobAssigned` (`JobAvailable` and `AcquireJobs` were never used),
  and assigned jobs go to that scale set's runners in assignment order. There is no way to tie a runner to a given job. All pumasi decides is which class's runner starts first.
- **So a level is passed on to the jobs in front.** If a high job is further back in a class's line, the jobs ahead of it count at the same level (`inherit`). The high job can only go once the jobs in front of it go, so this is the fastest way to get it out. The reason says who pulled them forward.
- **Room is kept for a higher job that waits.** On hosts where a job deferred for lack of room could go, no job of a lower level is newly placed in that evaluation. Within one level, small jobs fill the gaps as before. A lower job is held back no longer than headStart × the level difference (after that it is ahead in the line).
- **Nothing is pushed out.** Running jobs and runners already up have nothing to do with the line.
- **Applied at once.** On every evaluation the controller checks the config file's modification time, and if it changed, rereads only `priority` and `priorityHeadStart`. If it can't read them, it uses the previous rules. When the rules change, a `priority` row is left in `decisions`.
- **Runtime rules live in the ledger.** Rules from `pumasi priority add` are in the ledger (`priority_rules`) and are checked before the file's rules. Those with an end are left out of evaluation after it. The file is not rewritten because when a program edits a file people also edit, one of the two loses; to move a rule into the file, a person writes the one line `pumasi priority` shows.

**Expedite is room, not a level.** An expedited job ranks above every level (`1<<20 − expedite order`), and the one expedited earlier is in front. With this rank the mechanisms above work unchanged:
the jobs in front inherit it (`inherit` passes on the expedited mark too), and when there is no room, the hosts that job can go to are kept for it. One more condition was added to keeping a host: **a host the job would not fit even with every runner gone is not kept.** Keeping a host empty for a job that will never come, however long it waits, only blocks (the same holds for high jobs).

- **The key is (repo, run, job name).** The job id in scale set messages changes every time GitHub reassigns the job (5 minutes with no runner). The GitHub job id and the pumasi job id given at expedite time are used only to find the job.
- **A job GitHub still holds** (one an `overflow` class has not taken) is put in the line as "a job to come": it stands at the back of that class's line (jobs already taken go first), starts no runner, keeps room if there is room, and opens that class's number taken to at least 1.
  Once the job is actually assigned, it becomes an ordinary job in the line. Even then GitHub assigns the oldest job of those labels first, so there is no guarantee the "job to come" is exactly that job. pumasi says so at expedite time.
- **Jobs taken for an expedited job are not given back.** An `overflow` class gives back jobs it can't place (it lowers its number so GitHub reassigns them), but an expedited job and the jobs it pulled are held until room frees up.
- **Released**: when that job's row in the ledger is closed by a runner (it started), when it is closed because the run ended, or when it is gone from the line. For a job not in the line, GitHub is asked once a minute (`in_progress` means another runner took it, `completed` means it ended). The time from expedite to start and the runner that took it are kept in the `expedites` table.

**When will it start (forecast).** Each waiting job gets `starts in ~3m on server1, when e2e (chromium) ends`. `decide.Forecast` runs the current snapshot forward: a running job runs for the median of its last 10 run times and ends (if it is already past that, a tenth of it later, at least 15 seconds), `Decide` is called again at each end, and runner boot time is the median of recent runners. It runs placement itself, so the line, reserve, expedited jobs and blind holds are all reflected.
  What it doesn't know: jobs that will come later, hosts that will close or open (a person sits down, a connection drops). CPU pressure is assumed to ease once one job on that host ends. When a job with unknown run time is in the way, when it waits for a closed host, or when the time is past 2 hours, no time is given; only the wait reason remains.
  Why the median: for size, too little kills the job, so the max plus a margin is used; for a start time, being early and being late are equally wrong, which is better.
  How accurate (`go run ./internal/race/cmd`, 10 seeds): every job that waited more than 20 seconds got a time; the median error of the first time given was 2–16 seconds, p90 14–70 seconds, and 90–100% were "within 60 seconds or 30% of the time waited" (even with a long tail added where a tenth of run times double and a twentieth fail early). It mostly says too early (mean +1 to −21 seconds). In the demo, p90 is a little over 100 seconds because of desktops people sit at and hosts that drop off.

There is one **mode** now: during `high-only`, `Decide` does not place jobs that are neither expedited nor high (they stay in the line). It always has an end (default 1 hour, at most 24 hours), because a forgotten switch blocking every job is the worst accident this feature can cause. It is kept in the ledger's `settings`, so it survives restarts.

A handle not used: the `maxCapacity` sent when receiving messages caps the jobs assigned to that scale set (running ones included), and jobs over it stay unassigned and go to another scale set or fixed runners with the same labels (measured in verified.md).
pumasi takes jobs with no cap for now. Taking only what it can would let overflow jobs flow to fixed runners with the same labels, but that changes how "moving over" behaves, so it is decided separately.

### Size: nobody edits numbers

When people write limits, a job dies every time it grows, and someone raises the number. So the numbers are split in two: the **size placement counts** is measured, and the **limit that is enforced** is set by the host, not the job.

- **The job's key** = repo · workflow file (ref stripped) · job name · platform (OS/driver, `linux/docker`). The first three come in the waiting job's message, and the platform is that of the class that took the job, so the size is known before a runner starts.
  The class name is not in the key: move a job from `linux-s` to `linux-l` and its measured size follows.
  **Why the OS is in it**: a job with the same name on Linux and on Mac is a different program (a different toolchain, different binaries). Mixed, the larger one inflates both.
  **Why the driver is in it too**: what is measured differs. A container runner's sample is that container's whole cgroup (with `docker: inside`, including the daemon started inside and its containers); a native runner's sample is the runner process and its descendants, and what the job started with the host's docker is not included. The tools differ too (what is in the image vs what is installed on the host).
  Splitting is cheap: the same job rarely moves between two drivers on one OS, and when it does, its first run on the other side is placed once as a "job never measured". The cost of not splitting is a quietly wrong number.
  Architecture (arm64/amd64) and whether `docker: inside` is set are not split: differences within the same OS and driver are left to the max × 1.2 margin (no measurement backs this).
  **Old ledger**: rows from before the platform was recorded are filled in when the controller starts, with the OS/driver of the row's class if that class is in the current config (a class's OS is assumed not to change). Rows of classes gone from the config stay without a platform and are not samples, and that job is learned again.
  A matrix job has its values in its name (`build (linux)`), so each combination is separate. A job called through a reusable workflow comes with the name `calling job / inner job`, and its workflow is **the called file**.
  Calling the same file twice within one workflow still keeps them apart, but different workflows calling the same file with a job of the same name are merged under one key (it is just placed at the larger size).
  A job whose `name:` holds an expression that changes every run gets a new key every time and builds up no samples of its own; it is placed by "borrowing from the same workflow" below.
- **Sample** = the ledger row of a runner that finished and was cleaned up: memory is the peak without page cache (`mem_work_peak`), CPU is `cpu seconds / run time`.
  cgroup's `memory.peak` includes cache, so it is not used: a build that reads many files fills whatever it is given (real case: a job holding 300MiB that read a 1.5G file had a peak of 1950M, and 449M without cache).
  On Linux, `memory.current − (file − shmem)` is read every 5 seconds to catch the peak. On Mac and Windows it is a sum of process memory, so there is no cache in it to begin with.
  Old rows without the no-cache value are left out of samples. A run that lost a process at a memory limit only tells us "it needed more than the limit", so its sample is raised to at least the limit.
  **One runner's memory never exceeds the machine's physical memory.** The agent clips every sample to that value (on every OS). The Mac value is the sum of each process's footprint (the "Memory" column in Activity Monitor),
  which counts copy-on-write pages shared after fork, shared mappings and GPU buffers once per process, and counts compressed memory at its original size. Real case: on a 32G Mac, one job was measured at 113.8G.
  libproc has no value that measures one process tree without overlap (checking each region for sharing is too expensive for every sample), so the sum is kept and only capped. A clipped value can still be larger than the truth; that job is then placed alone next time as a "size no host can lend", by the rule below.
  **Such samples already in the ledger** (written by a version before the clipping) are left out of the estimate: the controller does not count a sample larger than the physical memory it last heard from each host, and notes `1 run that held more than its host's memory left out` in the estimate's source.
  The ledger keeps what the agent said (it is a record), and the filtering happens where learning happens (`size.Learn`): that is the only place estimates are made, and only the controller knows the hosts' memory. A sample cut off at a limit is stored clipped to the host's memory.
- **Estimate** = the max of the last 10 samples × 1.2 (× 1.5 for samples cut off at a limit), memory rounded up to 64M, floor 0.1cpu/256M. With no samples, the class's `cpus`/`memory` (default 2/4G).
  Why the max: a job that grew is believed at once, a job that shrank is believed after watching 10 runs. When wrong, it leans to the cheaper side.
- **A job never measured** is handled one of two ways.
  **If the same workflow has something known, it borrows**: the finished samples of the workflow's other jobs (last 30), and what jobs running now for over 3 minutes hold right now; the larger of the max of those × 1.2 and the class's first estimate. Since it borrows the largest, a small job is placed big for its first run (it learns its own size when it ends).
  **If the workflow has nothing known either, it is an "unknown job"**: the class's first estimate is only a guess, so that runner holds 3× the first estimate in memory until the job has run 3 minutes (CPU unchanged: a busy CPU only slows things down), and a host watching an unknown job takes the next unknown job only when that 3× is free. A host watching nothing takes one if the first estimate fits, because even on a small host where 3× does not fit, a job has to be measured once.
  After 3 minutes the runner goes back to max(estimate, current use), and what that job holds then becomes the size the rest of the workflow's jobs borrow.
  Why: a JVM build job guessed at 4G can pass 8G on its first run. When several such jobs come at once (a new workflow's matrix, the first day with an empty ledger), they are placed side by side by the guess and the host overflows. 3× and 3 minutes are chosen, not measured: a margin over that case (a little over 2×); a job that has not finished growing within 3 minutes is caught after that by "current use" and pressure detection. The price is that when unknown jobs bunch up, the later ones wait up to 3 minutes longer (or until the earlier job ends), and only once per job.
- **What a runner holds** = max(estimate, current use). The estimate is written to the ledger when the runner starts, and replaced with that job's estimate when GitHub reports the runner's job (JobStarted): a runner started for the longest-waiting job can get a different job.
- **A host's room** = `machine − Σ held by runners − current use by non-runners − memory reserve`; with a `budget`, the smaller of that and `budget − Σ held by runners`.
  "Use by non-runners" is measured by the agent (Linux `MemTotal − MemAvailable − runners' working memory`, Mac memorystatus, Windows free physical memory).
  The memory reserve is 10% of the machine (1–4G): memory does not stretch, and the measured values are a few seconds old.
- **A size no host can lend.** If the estimate is one that none of the hosts the class can go to (matching the class's `hosts` and OS, and having answered at least once; counted even if closed now) can **ever** lend,
  that is, larger than the largest `min(machine − memory reserve, budget)` (CPU: `min(cores, budget)`), waiting does not help that job. So the size on that axis (CPU and memory separately) is
  cut to **what that host can lend with no runners** ("a host's room" above with all runners removed) and placed: when the host is empty, the job runs there alone. If several hosts are empty, it goes to the one that can lend the most.
  While it waits, that host is kept for it as for any other waiting job (lower jobs are not let in). The reason carries `its size 6.2cpu/127.2G is more than any host of mac-diag can ever lend (10.0cpu/29.0G at most): it runs alone on mac-a`,
  and the waiting job's entry in `explain` says the same, plus "the measured value may count shared memory twice". An `overflow` class's "how many more can be placed" is counted by the same rule (one per empty host).
  If a larger host is only closed for now, the size is not cut and the job waits for that host. Hosts that never answered (size unknown) are not counted, so one large host that is off does not make a job wait forever.
  Why: in a real case, one job's mismeasured value (113.8G) made the estimate 127.2G, which never fit the class's only host (32G), so the jobs GitHub gave that class waited 140 minutes. The job's key has no class, so a value measured in another class blocked this class.
- **Limits.** The estimate is enforced nowhere. All a runner gets is (a) the class's `limit`, or without one, (b) the memory limit that protects the host = 80% of the machine (or the `budget` memory if smaller). CPU is not limited without (a).
  **(b) is the line between "never kill a running job" and "never kill the host"**: one runner passing 80% of the machine is not a problem of that job's size but one that affects every job on the machine, so only then does the kernel kill the process that went over.
  Several runners growing together until the machine runs out cannot be stopped by limits; the memory reserve and pressure detection only stop new runners first. Mac has no way to apply either (a) or (b).
- **CPU is shared (`cpuOvercommit`, default 1.5).** Memory room is as above. CPU room is `cores × cpuOvercommit − CPU used outside pumasi − CPU held by runners`.
  But only on a host that meets all four conditions: it is a server, has no cpu `budget`, measures CPU pressure (PSI) (Linux), and has a CPU pressure threshold (40). Everywhere else it is the cores as they are.
  Why: when CPU is short, jobs share it and slow down but lose nothing, and CPU pressure says directly whether it is short. When memory is short, jobs die, and current use does not tell the peak to come. So only memory is held strictly to the estimate, unless `memOvercommit` (off by default) is set.
- **Memory is shared only when asked (`memOvercommit`, 1 = off, at most 2).** On a server that measures memory pressure, memory room is the least of `lent × memOvercommit − memory held by runners` and `lent − memory runners use now`, where a runner counts at its whole charge until its job has run 3 minutes (`size.Settle`), when it has no job, or when nothing of it is measured, and so do runners placed in the same pass. The first bounds how many large peaks can meet; the second keeps every new job's whole estimate inside what is free at the moment it is placed.
  The basis for 1.5: an estimate is the largest average of the last 10 runs plus 20%. The 20% is margin for memory's momentary peak; CPU's momentary peak only slows the job.
  Even in the worst case, where every job placed up to 1.5× uses its own peak average, demand is 1.5 / 1.2 = 1.25× the cores. Then each job is at most 20% slower, and if CPU pressure rises before that, nothing more is placed.
  In the `go run ./internal/race/cmd` simulation (a model where sharing cores slows jobs proportionally), going past 1.5 (2, 3) did not cut waits further (memory fills first). Even in the worst flow, where jobs use all their CPU from start to end, run time grew by 2% at p90.
  Desktops and a cpu `budget` are a person's share or a promise, so they are not exceeded (the agent also refuses a start beyond its budget). Mac and Windows cannot measure CPU pressure and so have nothing to stop it, so they are not exceeded.
  The start reason says when cores were exceeded (`cores shared: runners hold …cpu of … there, cpu pressure …`). The `Xcpu free` in a wait reason is counted with this room.
- **What you see.** A start decision's reason states the size and its source (`takes 0.4cpu/1.8G of the free … for build (learned from 3 runs, …)`), and when an estimate moves by more than a quarter, an `estimate` decision is left in `decisions`. `status` and the dashboard show each runner's estimate and current use, and each job's next size, last run, recent max and sample count.

### Keeping runners up ahead (`warm`): taking runner boot time out of the wait

pumasi starts a runner after a job comes. So even with plenty of room, every job waits for a runner to boot (JIT registration + container start, 8–10 seconds). Fixed runners that are already up have no such wait.
So each class keeps a few runners up without a job. GitHub gives a job straight to a listening runner of that class.

- **How many.** Not set by people. It is learned from how jobs of that class came in the last 30 minutes (`decide.WarmWindow`): jobs that came within 15 seconds of each other (one push's workflows, one matrix) count as one batch, and the count is the size of the largest batch (`decide.WarmCount`).
  A class that had only one batch (a once-a-day deploy) gets 0: one arrival says nothing about the next. After 30 quiet minutes it becomes 0, and the remaining runners are reclaimed by the usual idle timeout (5 minutes).
  `warm` (default 8) is the cap. `warm: 0` turns it off. Overflow classes don't have it.
- **Size.** Which job will come is unknown, so each holds the size of the largest job the class got recently (the same value as an overflow class's next-job size). When a job comes, it switches to that job's size. Memory is held strictly.
- **Where.** Only in room no waiting job wants: not on a host kept for a waiting job, not for a class that has jobs waiting for room, and not during high-only. `maxStarting` and `reserve` still apply.
- **Giving way.** When another class's waiting job would fit only in room held by runners without a job, those runners are stopped and the job is placed in the same plan (start reason `once 1 spare runner(s) without a job give it up`). The number an overflow class can take also counts that room as free.
  Only "spares" give way: the class's runners without a job, minus the jobs GitHub holds for that class. A runner whose worker is running (the job started but GitHub's notice is late) is not a spare.
  Stopping goes through deleting the runner on GitHub first, so if it got a job at that moment, it cannot be deleted and is left alone.
- **People first, and pressure.** When a host stops taking that class, its spare runners leave. If they stayed, GitHub would give the next job to that host without asking. A person at the desktop, a full disk or a quarantine sends them away at once. Disk, CPU or memory pressure over its threshold stops new runners at once, but the spares already up leave only once it has lasted 30 seconds (`PressureGrace`): a few seconds of a compile or a burst of writes on the server should not throw away the runners the next jobs would have found up. The harness's pressure never crosses a threshold in the steady cases (peak cpu pressure 24 of 40 at 15-25 s), so it measures no change from this; it has no variant with pressure spikes.
- **idle timeout.** The `Warm` runners per class that most recently started listening have no idle timeout. Any beyond that, and those on hosts not taking jobs, stop after 5 minutes as usual. On a host that stopped taking the class, the stop says so (`host closed: <host> disk pressure 52; not kept warm there (no job 5m0s after listening)`), not only the wait.
- **`warmMin`.** Set on a class, it keeps that many up even when the learned count is smaller (sized at the largest of the jobs the class got last). These runners do not give way: the operator wrote that "this class must not wait". On a host that stops taking jobs (a person, pressure) they leave like other spares.
  In the harness, with `warmMin: 1` on the deploy class (native boot, `needs`, 10 seeds): deploy-api's wait went from 8–11 seconds on average to 0.6 seconds, and at most 1 second even in the busiest flow (15–25 seconds). The cost is the 6–7G that runner holds, and other jobs waiting that much longer when room is short: overall wait p90 went 18.7 → 23.5 seconds in the 25–40 second flow (16.3 → 18.9 seconds with `warm` on), and 94.5 → 100.5 seconds in the 15–25 second flow. When it was allowed to give way, deploy-api again waited up to 36–37 seconds when busy, because after it gave way another job took the room.

**Why hold the size ahead of time.** If a runner started without holding room, by the time a job came the host's memory might already be given to other jobs. Held room is given back by giving way, so the cost falls not on waiting jobs but on room nobody wants.

**Measured.** `go run ./internal/race/cmd`, the same 4 hosts and the same jobs, mean of 10 seeds, 8 seconds for a runner to boot:

| Push interval | Fixed per class (tuned after the fact) | pumasi, without warm | pumasi |
|---|---|---|---|
| 50–70 s | 0:01 / 0:02 / 1:20 | 0:09 / 0:10 / 0:18 | 0:01 / 0:08 / 0:14 |
| 35–55 s | 0:01 / 0:02 / 1:42 | 0:09 / 0:10 / 0:39 | 0:01 / 0:09 / 0:21 |
| 25–40 s | 0:01 / 0:12 / 2:19 | 0:09 / 0:25 / 1:26 | 0:05 / 0:24 / 1:18 |

(Wait median / p90 / max.) In flows with room to spare, the median matches fixed runners, and the max is shorter in every flow. In the busiest flow, room is full and there are few places to start runners ahead, so the median only gets to 0:05. p90 is still 8–9 seconds:
the first push (nothing learned yet), jobs that come once a day, and jobs on a host (the Mac) that cannot hold room for one more of the class's largest job next to a big job that is running.
Cost: room held by runners without a job averages 17–30% of memory and 23–39% of CPU (2–4% without warm). 82–92% of the runners started ahead got a job, and 0.5–4.6 runners per run (124 jobs) stopped without one.
The quieter it is, the more room is held, because it uses room that is left over. The simulation takes GitHub's delay in giving a job to a listening runner as 0 (the same for fixed runners).

**Delayed jobs.** Even with giving way, some jobs start late because of runners without a job: a runner still booting cannot give way, and sometimes what a giving-way runner holds is enough memory but not enough CPU.
The same moment's snapshot is placed again with only the runners started ahead without a job removed, and the waiting jobs that would then have started are counted one tick (2 seconds) at a time (`warmCost`). 10 seeds, about 124 jobs per run:

| Push interval | Delayed jobs / total seconds delayed (most-delayed job) | Total wait cut by `warm` |
|---|---|---|
| 50–70 s | 0.1–0.7 / 0–4 s (4–6 s) | 712–838 s |
| 35–55 s | 0.7–1.6 / 2–8 s (4–8 s) | 679–823 s |
| 25–40 s | 2.3–2.9 / 9–14 s (6–22 s) | 435–541 s |
| 15–25 s | 0.5–1.6 / 2–6 s (6–10 s) | 264–343 s |

(The ranges are across flows with an 8-second runner boot, the native distribution, and `needs`.) The seconds delayed are at most 3% of the wait cut, so this was not fixed. Shrinking the size from the class's largest job to a typical size was not done either: a big job landing on a runner that held little would hold more than the host's memory.

**Cost by class.** What a warm runner costs is the room it holds without a job (GB times seconds); what it buys is the boot time its job did not wait. Per class, 10 seeds, 8-second boot, GB·s held idle per second of wait saved, and the share of warm runners that got a job (measured before measured cores on a cpu budget, below, were taken in; the Mac's figures would move with them):

| Push interval | pr-checks (4.2G) | e2e (13.1G) | macos (8.9G) | build (15.2G) |
|---|---|---|---|---|
| 35–55 s | 36, 91% | 119, 85% | 92, 75% | 579, 52% |
| 25–40 s | 30, 85% | 161, 75% | 133, 67% | 2435, 8% |
| 15–25 s | 49, 74% | 193, 62% | 399, 50% | 2284, 8% |

A small class that comes in batches (one push's five pr checks) pays its room back many times over; the build class, one job a push on one host, holds 15G for a job that comes about half the time at 35–55 s and seldom when it is busier. With native boot times and `needs`, pr-checks stays cheapest (50–66) and build costs 636–1881; e2e costs more than build at 15–25 s (2466, 21% taken), and deploy's warm runner is almost never taken. This is a measurement, not a rule: the defaults stay as they are, and no class gets 0 for a low share taken.

### Starting ahead (`ahead`): jobs that come through `needs:`

A job with `needs:` (e2e after unit tests, a web deploy after an api deploy) gets a runner from GitHub only after the job before it ends. A runner started then means that job always waits for the boot. `warm` sometimes cannot cover this: a class with only one batch, like a once-a-day deploy chain, and the first push.
So pumasi watches when the earlier job will end and starts that much earlier.

- **Who comes after whom.** Learned from the ledger (`decide.LearnNeeds`, the last 7 days, every 10 minutes). In one workflow run, a job that came more than 15 seconds after the first jobs is taken to have waited for a job in the same run that ended just before it (within 1 minute). If that happened more than twice, and in more than half of the runs where the earlier job ended, the pair is kept, and the median time from that end to the arrival is used as the delay. Manual reruns and jobs that waited for approval take over 1 minute, so they don't become pairs.
- **When.** When a running job will end is the same value as the wait ETA (the median of that job's recent run times, `decide.EndOf`). If the job after it is likely to come within runner boot time + one round (`evaluateEvery`), one runner is started for that job's class. Jobs already here and jobs more than one step away are not counted.
- **Size and room.** It holds that job's size. Where, giving way, pressure and idle timeout are as for `warm`: it starts only in room no waiting job wants, and when the job comes or the expectation lapses after 1 minute, it is reclaimed like a normal runner. A runner already up through `warm` is counted.
- The start reason shows `ahead: e2e expected in ~6s, when unit ends (1 of 1 expected), …`. How many are expected now is `classes[].soon` in `/api/state`. To turn it off, `ahead: false`.

**Measured.** The same harness with `needs:` added (the two e2e branches after unit-tests, size-report after label-check, deploy-web after deploy-api, 1.5–4.5 seconds after the end), with runner boot time drawn from the distribution of native runners measured on real hosts (median about 4.8 seconds, one in five 5.7–12 seconds, one in thirty-three 12–36 seconds). Pairs are learned from the previous 3 days of flow. Mean of 10 seeds:

| Push interval | Setup | Wait median / p90 / max | `needs` jobs median / p90 | Memory held by runners without a job | Runners stopped without a job |
|---|---|---|---|---|---|
| 35–55 s | Fixed per class | 0:01 / 0:02 / 1:21 | 0:01 / 0:03 | - | - |
| | pumasi, both off | 0:07 / 0:11 / 0:36 | 0:07 / 0:11 | 3.9G | 0 |
| | `ahead` only | 0:06 / 0:09 / 0:35 | 0:02 / 0:09 | 5.8G | 0.9 |
| | `warm` only | 0:01 / 0:07 / 0:25 | 0:01 / 0:07 | 48.6G | 6.2 |
| | Both (default) | 0:01 / 0:06 / 0:19 | 0:01 / 0:05 | 49.2G | 7.1 |
| 25–40 s | Fixed per class | 0:01 / 0:08 / 2:18 | 0:01 / 0:25 | - | - |
| | pumasi, both off | 0:07 / 0:21 / 1:00 | 0:08 / 0:35 | 4.5G | 0 |
| | `ahead` only | 0:06 / 0:20 / 1:00 | 0:05 / 0:34 | 6.2G | 0.9 |
| | `warm` only | 0:03 / 0:18 / 1:07 | 0:06 / 0:32 | 37.4G | 12.7 |
| | Both (default) | 0:02 / 0:19 / 0:57 | 0:04 / 0:32 | 38.5G | 12.8 |

98–100% of the runners started ahead got that job. `ahead` alone cuts the `needs` jobs' median from 0:07 to 0:02, and holds an eighth of the memory `warm` holds. With `warm` on, what it adds is small (p90 0:07 → 0:05, max 0:25 → 0:19). The once-a-day deploy-web, which `warm` cannot cover, waits 8.0 seconds on average, and 3.2–3.7 seconds when started ahead.
The `needs` jobs' p90 does not drop as far as with fixed runners, for two reasons: when the earlier job ends sooner than its median, the runner is late, and the tail of boot time (12–36 seconds) cannot be known ahead. Starting earlier (3–18 seconds more, taking the end at the 10th percentile of run time) moved p90 only within 1–2 seconds and only held more room, so the default was left as it is. In the busiest flow, p90 is time spent waiting for room, which this does not cut.

### When the jobs change: against fixed runners tuned once

The fixed per-class runners above were tuned knowing the flow in advance, so they are hard to beat on that same flow. But CI changes. So the fixed runners were tuned to the flow "before the change", and pumasi, with the runs before the change already measured, ran the flow after the change (`race.DriftTable`).
The changes are four that CI often goes through, fixed before the runs: every job 30% bigger (time, CPU, memory), heavy jobs (webkit e2e, image build) on every push, a new 5–7G job in pr-checks, and PRs halved with a nightly matrix (8 e2e + 2 builds) twice.
The comparison also includes "per-class, retuned" (retuned knowing the changed flow in advance): the case where someone noticed and fixed it.

Pushes every 35–55 seconds, mean of 40 seeds (a change that goes wrong once in many runs shows only with this many; the table counts the runs it happened in). Wait median / p90 / max, the number of jobs that went over the memory their runner got (per run), and seconds some host's jobs used more than its room:

| Change | Per-class, tuned before the change | Per-class, retuned | pumasi |
|---|---|---|---|
| None | 0:01 / 0:02 / 2:14 | (same) | 0:01 / 0:09 / 0:23 |
| Jobs 30% bigger | 0:01 / 0:22 / 4:59, 45 jobs over, a host over its room for 81 s (in 36 of 40 runs) | 0:16 / 1:52 / 6:17 | 0:09 / 1:32 / 3:34, a host over its room for 4 s (in 1 of 40 runs) |
| Heavy jobs every time | 0:01 / 3:36 / 20:41 | 0:02 / 1:04 / 5:55 | 0:10 / 1:23 / 2:31 |
| New 5–7G job | 0:02 / 0:22 / 3:25, 18 jobs over | 0:05 / 0:30 / 3:08 | 0:09 / 0:31 / 1:19 |
| Nightly | 0:01 / 2:49 / 7:45 | 0:54 / 2:53 / 4:46 | 0:17 / 2:41 / 3:42 |

- Fixed runners tuned once do not get slower when jobs change. Instead something else breaks quietly: bigger jobs and new jobs go over their runner's memory (if that runner has a memory limit the job dies, otherwise the host overflows), and the line of a class that comes more often than the slots it was sized for grows to 20 minutes.
- pumasi went over a host's room once in 40 runs, nobody having changed a number: with jobs 30% bigger, at seed 21, the spare Linux box held more than its room for 174 s at 35–55 s (to 104% of it) and 172 s at 25–40 s (to 101%), never past its physical memory. Bigger jobs went over their estimate the first few times; placement counts current use, but in that run two grown e2e jobs on the spare host outgrew what they were placed at before their estimates caught up. With 10 seeds this did not show, and this document said 0 s over until the seeds were raised to 40.
  Its max wait was shorter than per-class tuned before the change in all 8 cases (two speeds × four changes).
  Among the five default-runner and pumasi setups the harness prints (the three above, plus fixed runners of one size per host, and "split": fixed small 4G and large runners) it was the shortest in 4 cases (new job, nightly), and in the other 4 split was the shortest; in the case of bigger jobs, split got there with 36 jobs per run going over their runner's memory.
- Where it loses: the median. The changed flow has more work, so less room is left, and with nowhere to start runners ahead, boot time (8 seconds) shows again. Per-class tuned once keeps a 0:01 median while going over memory. pumasi's median is shorter than per-class retuned with jobs bigger and nightly, longer with heavy jobs (0:10 against 0:02) and the new job (0:09 against 0:05).
- With jobs 30% bigger, pumasi's max (3:34) is shorter than per-class retuned's (6:17), p90 1:32 against 1:52. Of the setups that keep to memory it is the fastest there; only those that go over memory are faster.
- **Measured cores on a cpu budget: taken although they missed their criterion.** The Mac is where jobs 30% bigger hurt pumasi most. Its two macOS jobs grow past 8 cores together with the 20% margin, and the Mac lends a cpu budget of 8 and shows no cpu pressure, so pumasi held the second job back: 6:02 at p90 and max (3:45 at 25–40 s), where its default runners started them in 0:11. Now, on a host with a cpu budget and no cpu pressure to show (a Mac, Windows, a desktop without PSI), a job measured in earlier runs counts its measured cores against the budget, its estimate without the margin, or what it uses now when that is more; memory stays strict, and a job never measured counts as before. The runner still holds the full estimate in the ledger, and the margin comes off it once per round.
  The criterion, written before the run: the Mac's p90 and max at most 0:30 at both paces, the whole stream's p90 and max at most ARC's sized again, no steady case worse, nothing killed, host memory no worse. The result: the Mac 0:40 at 35–55 s (**missed**) and 0:30 at 25–40 s (met, 29.6 s); 22 of 40 runs still had a Mac job wait over 30 s at 35–55 s. The whole stream met it (1:32 / 3:34 against 1:40 / 3:46; 3:45 / 6:05 against 4:07 / 6:19), nothing was killed and the one host overrun is the same run as before. The steady 35–55 s native max got **worse**, 0:19 → 0:22.
  The cost: the Mac's jobs now run past its cpu budget for 78 s per run (50 s at 25–40 s), where pumasi's went past it for 15 s; its default runners do 77 and 49 s. At most 0.55 cores over.
  Why it was taken anyway: what is left of the wait is the budget itself. Grown, the two macOS jobs often measure above 8 cores together (4.67 + 3.42 in one run), and waiting less than that would mean lending past the budget; taking the margin off is all counting can do, and it took the wait from 6:02 to 0:40. Memory, whose shortage kills a job where short cpu only slows it, stays strict.
- With pushes every 25–40 seconds the shape is the same. The full table is the drift table printed by `go run ./internal/race/cmd`.

### Against default runners and k3s with ARC

Teams run self-hosted runners in three ways. The harness now runs all three on the same four hosts and the same stream (`race.CompareTable`, and ARC rows in `race.DriftTable`):

- **Default runners**: `actions/runner` installed as a service, always up, taking any job of its labels. One runner per machine (`fixed-one`), or several per machine sized by hand, the three ways above (`fixed`, `fixed-split`, `fixed-per-class`).
- **k3s with ARC**: Actions Runner Controller runner scale sets on a k3s cluster made of the three Linux hosts (the desktop included). The Mac cannot be a k3s node, so its jobs run on default runners beside the cluster (fixed-per-class's two, 8G each), as a team would keep them.
- **pumasi**, as configured (`warm` and `ahead` on), and without `warm`.

**What would make each claim true.** Written in `internal/race/arc.go` and committed before any run:

| Claim | True only if | Held? |
|---|---|---|
| pumasi waits less than default runners | pumasi's p90 and max are both lower than one runner per machine and than `fixed` (sized to the largest job), at every pace | Yes, at all three paces and both ways of coming up. Not claimed against `fixed-per-class` and `fixed-split`, which know the stream in advance; at 35–55 s their p90 is lower than pumasi's (the median ties at 0:01) |
| pumasi waits less than ARC when nothing changes | pumasi's p90 and max are both lower than ARC's with requests tuned as `fixed-per-class` is | **No.** It held in 1 of 6 cases (35–55 s, native). In the other 5, ARC's max was lower (by 3–21 s) and in 3 its p90 too (one more ties). pumasi's median is lower in all 6. With the desktop left out of the cluster, it holds in all 6; with ARC kept to the desktop's cpu budget as pumasi is (`arc-deskbudget`), in 4 of 6 (p90 and max at most ARC's); with the desktop scheduled last (`arc-desklast`), in 2 of 6 |
| When jobs grow after the requests were set, ARC kills jobs or overflows hosts, and pumasi does neither | with limit = request ARC has kills and lost minutes; with no limit it has seconds over a host's memory; pumasi has neither in every drift case | **ARC: yes. pumasi: no** — it killed nothing, but in 1 of 40 runs at each pace (jobs 30% bigger, seed 21) the spare host held more than its room, for 174 s and 172 s. ARC without a limit went over in 38 of 40 runs (40 of 40 at 25–40 s) |
| The Mac's jobs run on default runners beside the cluster | no macOS job on a k3s node, every macOS job on the Mac's default runners | Yes (tested). That they wait less on pumasi: **no**, they wait more (p90 0:09 against 0:01; median 0:01 against 0:00) |
| k3s costs memory and cpu on every node | from the cited figures | Yes, 2.55G and 0.17 cpu in all. Without that cost ARC's waits move by 0–10 s |
| Room held by runners with no job, one definition for all | shown | On the Linux hosts pumasi holds far more than ARC (43G against 6G at 35–55 s), and less than the tuned default runners (71–78G) |

**How ARC is modelled, and the source of each figure.** Where no source gives a number, it says assumption; each assumption has a run on either side of it.

| What | In the harness | Source |
|---|---|---|
| Pods a scale set wants | `minRunners` + jobs assigned, no maximum; `minRunners` 0, and 1 as a variant | The chart's defaults leave both unset, so min 0 and max `MaxInt32`; the listener computes `min(MinRunners+count, MaxRunners)` ([values.yaml](https://github.com/actions/actions-runner-controller/blob/master/charts/gha-runner-scale-set/values.yaml), `cmd/ghalistener/scaler/scaler.go`) |
| Where a pod goes | the scheduler binds a pending pod where its requests fit allocatable less the requests already bound, scoring LeastAllocated; measured use plays no part; a pod that fits nowhere waits and does not block the pods behind it | `LeastAllocated` is the default ([scheduler config](https://kubernetes.io/docs/reference/scheduling/config/)) |
| Allocatable | the same room every setup gets (`Host.Room`: the host's other use, the memory reserve and a desktop's budget taken out, as if `system-reserved` were set to them) less k3s's own use | Assumption, and the generous reading: it gives ARC a desktop's budget without anyone watching the desktop |
| k3s's own use | server node 1.6G and 0.06 cpu, each agent node 0.275G and 0.03 cpu | [k3s resource profiling](https://docs.k3s.io/reference/resource-profiling) (95th percentile: server with a workload 1596–1606M, 6% of a core; agent 275M, 3%) |
| ARC's controller and listeners | 0.4G and 0.05 cpu on the server node | Assumption. The controller chart's commented example is 128Mi; no measured figure was found |
| Requests | memory: each class's largest job in the stream, rounded up to a whole GiB, as `fixed-per-class` slots are sized (known in advance, no margin). cpu: that job's average cores over 1.5, pumasi's own `cpuOvercommit`; no cpu limit | Assumption: what an operator who knew the jobs would write. The chart sets no requests. Variants: memory with pumasi's 20% margin (`arc-margin`), cpu at peak cores (`arc-peakcpu`), memory at the class's median job with no limit (`arc-packed`) |
| Time from assignment to the pod taking the job | the same as a pumasi runner once placed (8 s, or the native distribution measured on real hosts) | Assumption. No source measures it with the image already on the node: a re-created pod went from Pending to Running in about 1 s on k3d ([#4155](https://github.com/actions/actions-runner-controller/issues/4155)); users report about 20 s between a job's running time and total time ([#3080](https://github.com/actions/actions-runner-controller/discussions/3080)), jobs waiting 30 to over 90 s for a runner ([#3704](https://github.com/actions/actions-runner-controller/issues/3704)), and 30 pods created in 15 s ([#3276](https://github.com/actions/actions-runner-controller/issues/3276)). Variants: half the time (`arc-fast`), 20 s more (`arc-slow`) |
| Memory limit | limit = request: a job is killed the moment it passes it, rerun once at once, and if killed again left failed. Without a limit, a job uses what it needs and the node may go over | Fail fast is the kind reading: in [#4155](https://github.com/actions/actions-runner-controller/issues/4155) an OOMKilled runner pod stays Running and is cleaned up only after a 10-minute timeout, and in [#4436](https://github.com/actions/actions-runner-controller/issues/4436) (cgroup v2, dind) the pod hangs and the job ends only at `timeout-minutes`. Kubelet eviction under node pressure is not modelled |
| A desktop someone sits at | not run for any setup: the harness has no such variant | Kubernetes has no notion of a person at the node; someone has to cordon it |

pumasi's own agent and controller use memory too. It was not measured, and the harness charges nothing for it. Default runners as services are charged nothing either.

**When nothing changes.** Mean of 10 seeds. Wait median / p90 / max at three push intervals (15–25 s is new to the harness code; until now only the `warmMin` paragraph above used it). Seconds per run some job on the desktop ran past the cores it lends (its cpu budget) are at the three paces. The Mac's jobs, room held by runners with no job, and where the jobs ran are at 35–55 s. Two ARC rows hold the desktop to what pumasi holds it to: its allocatable cpu set to the budget over 1.5, since requests are cores over 1.5, so that its pods' real use stays within the budget (`arc-deskbudget`), or a `PreferNoSchedule` taint so the scheduler takes it last (`arc-desklast`):

Runners and pods up in 8 seconds:

| Setup | 35–55 s | 25–40 s | 15–25 s | Secs over the desktop's cpu budget | Mac jobs | Idle held (on Linux) | Jobs on server / Mac / desktop / spare |
|---|---|---|---|---|---|---|---|
| One default runner per machine | 19:44 / 39:15 / 44:25 | 21:52 / 42:38 / 47:38 | 23:56 / 46:01 / 51:18 | 0 / 0 / 0 | 1:37 / 2:55 / 2:55 | 6.6 cpu / 18.8G (2.9G) | 38 / 7 / 38 / 39 |
| Default, sized to the largest job | 0:31 / 1:20 / 1:47 | 1:50 / 3:57 / 4:36 | 3:22 / 6:56 / 7:52 | 0 / 0 / 0 | 0:00 / 0:01 / 0:01 | 13.1 cpu / 32.1G (24.2G) | 76 / 7 / 19 / 19 |
| Default, split (tuned) | 0:01 / 0:05 / 0:27 | 0:06 / 0:30 / 1:24 | 1:12 / 2:25 / 3:21 | 5 / 11 / 39 | 0:00 / 0:01 / 0:01 | 27.3 cpu / 77.7G (70.5G) | 98 / 7 / 15 / 2 |
| Default, per class (tuned) | 0:01 / 0:02 / 1:42 | 0:01 / 0:12 / 2:19 | 0:46 / 1:47 / 4:09 | 0 / 4 / 21 | 0:00 / 0:01 / 0:01 | 35.4 cpu / 85.4G (78.1G) | 85 / 7 / 19 / 10 |
| k3s + ARC | 0:09 / 0:10 / 0:16 | 0:09 / 0:21 / 1:15 | 0:20 / 2:10 / 3:21 | 3 / 7 / 16 | 0:00 / 0:01 / 0:01 | 5.1 cpu / 12.9G (5.6G) | 51 / 7 / 29 / 35 |
| k3s + ARC, `minRunners` 1 | 0:08 / 0:11 / 0:22 | 0:08 / 0:28 / 1:10 | 0:40 / 2:09 / 3:38 | 5 / 10 / 19 | 0:00 / 0:01 / 0:01 | 12.8 cpu / 41.9G (34.7G) | 52 / 7 / 31 / 32 |
| k3s + ARC, kept to the desktop's cpu budget | 0:09 / 0:10 / 0:22 | 0:10 / 0:28 / 1:36 | 0:35 / 2:23 / 3:36 | 0 / 0 / 0 | 0:00 / 0:01 / 0:01 | 5.1 cpu / 12.9G (5.6G) | 55 / 7 / 23 / 36 |
| k3s + ARC, desktop scheduled last | 0:09 / 0:10 / 0:28 | 0:09 / 0:23 / 1:11 | 0:25 / 2:02 / 3:45 | 0 / 0 / 11 | 0:00 / 0:01 / 0:01 | 5.1 cpu / 12.9G (5.6G) | 69 / 7 / 3 / 42 |
| pumasi, without `warm` | 0:09 / 0:10 / 0:39 | 0:09 / 0:25 / 1:26 | 0:15 / 2:21 / 3:38 | 0 / 0 / 0 | 0:08 / 0:09 / 0:09 | 2.1 cpu / 5.1G (4.7G) | 74 / 7 / 6 / 35 |
| pumasi | 0:01 / 0:09 / 0:21 | 0:05 / 0:24 / 1:18 | 0:15 / 2:11 / 3:42 | 0 / 0 / 0 | 0:01 / 0:09 / 0:09 | 21.7 cpu / 48.5G (42.6G) | 70 / 7 / 14 / 31 |

Native boot times and `needs:`:

| Setup | 35–55 s | 25–40 s | 15–25 s | Secs over the desktop's cpu budget | Mac jobs | Idle held (on Linux) |
|---|---|---|---|---|---|---|
| Default, sized to the largest job | 0:12 / 0:52 / 1:16 | 0:57 / 2:14 / 2:42 | 1:36 / 3:56 / 4:35 | 0 / 0 / 0 | 0:00 / 0:01 / 0:01 | 17.0 cpu / 42.6G (34.1G) |
| Default, per class (tuned) | 0:01 / 0:02 / 1:21 | 0:01 / 0:08 / 2:18 | 0:34 / 1:26 / 3:52 | 0 / 6 / 21 | 0:00 / 0:01 / 0:01 | 39.6 cpu / 95.9G (87.7G) |
| k3s + ARC | 0:07 / 0:10 / 0:29 | 0:07 / 0:18 / 0:54 | 0:08 / 1:22 / 2:12 | 0 / 4 / 8 | 0:00 / 0:01 / 0:01 | 5.2 cpu / 12.5G (4.1G) |
| k3s + ARC, `minRunners` 1 | 0:04 / 0:07 / 0:22 | 0:06 / 0:20 / 1:02 | 0:07 / 1:40 / 2:52 | 3 / 8 / 26 | 0:00 / 0:01 / 0:01 | 13.2 cpu / 42.9G (34.6G) |
| k3s + ARC, kept to the desktop's cpu budget | 0:07 / 0:10 / 0:31 | 0:07 / 0:22 / 0:58 | 0:09 / 1:31 / 2:18 | 0 / 0 / 0 | 0:00 / 0:01 / 0:01 | 5.2 cpu / 12.5G (4.1G) |
| k3s + ARC, desktop scheduled last | 0:07 / 0:10 / 0:29 | 0:07 / 0:18 / 0:54 | 0:08 / 1:20 / 2:12 | 0 / 0 / 0 | 0:00 / 0:01 / 0:01 | 5.2 cpu / 12.5G (4.1G) |
| pumasi | 0:01 / 0:05 / 0:22 | 0:02 / 0:18 / 0:57 | 0:06 / 1:34 / 2:26 | 0 / 0 / 0 | 0:01 / 0:08 / 0:08 | 23.2 cpu / 52.6G (46.4G) |

ARC with each assumption moved (8 seconds; the other rows' figures stay as above):

| Variant | 35–55 s | 25–40 s | 15–25 s | What else changed |
|---|---|---|---|---|
| As tuned | 0:09 / 0:10 / 0:16 | 0:09 / 0:21 / 1:15 | 0:20 / 2:10 / 3:21 | the desktop's jobs used more cores than it lends for 3–16 s per run (pumasi: 0) |
| Pods up in half the time | 0:05 / 0:06 / 0:10 | 0:05 / 0:16 / 0:49 | 0:15 / 1:50 / 3:24 | |
| Pods up 20 s later | 0:29 / 0:30 / 0:36 | 0:29 / 0:41 / 1:35 | 0:40 / 2:30 / 3:41 | |
| Memory requests with a 20% margin | 0:09 / 0:15 / 0:55 | 0:14 / 0:58 / 2:58 | 0:38 / 3:22 / 5:19 | |
| cpu requests at peak cores | 0:09 / 0:21 / 1:16 | 0:22 / 1:15 / 4:07 | 1:10 / 3:38 / 6:11 | |
| Memory at the class's median job, no limit | 0:09 / 0:10 / 0:10 | 0:09 / 0:10 / 0:23 | 0:11 / 0:59 / 2:17 | 49 jobs per run past their request; a host over its memory 2 / 14 / 126 s per run |
| k3s charged nothing | 0:09 / 0:10 / 0:17 | 0:09 / 0:18 / 1:13 | 0:23 / 2:00 / 3:21 | |
| The desktop not a node | 0:09 / 0:16 / 0:51 | 0:15 / 1:10 / 2:55 | 0:58 / 3:30 / 5:05 | its 29 jobs per run go to the servers |
| The desktop's allocatable cpu = its budget / 1.5 | 0:09 / 0:10 / 0:22 | 0:10 / 0:28 / 1:36 | 0:35 / 2:23 / 3:36 | 0 s over the desktop's budget; 23 jobs per run on it |
| The desktop scheduled last (`PreferNoSchedule`) | 0:09 / 0:10 / 0:28 | 0:09 / 0:23 / 1:11 | 0:25 / 2:02 / 3:45 | 3 jobs per run on it at 35–55 s; 11 s over its budget at 15–25 s |

- Where pumasi wins: the median. Runners kept warm are up when the job comes; an ARC pod comes up after the job, so ARC's median is its boot time (0:07–0:09 against 0:01–0:05 at the two quieter paces). `minRunners: 1` keeps one pod per scale set, which covers one job of a push's four or five pr checks: the median moves by 1–3 seconds, and it holds 42G.
- Where pumasi loses: the tail, when ARC's requests are exactly the stream's largest jobs. ARC's max is lower in 5 of 6 cases, by 3–21 s (two of them by 3 s, about one round), and it gains most in the busiest flow (3:21 against 3:42, and 2:12 against 2:26 with native boot times).
  Each run that moves one of ARC's settings takes the edge away: memory requests with pumasi's 20% margin (max 2:58 against pumasi's 1:18 at 25–40 s), cpu requested at peak cores instead of shared 1.5 times (4:07), and most of all the desktop. ARC uses it as a full node and put 22–30 jobs per run on it, where pumasi put 9–14 (pumasi uses a desktop after the servers fill, and keeps to its cpu budget; ARC's jobs went over the desktop's cpu budget for up to 16 s per run). Left out of the cluster, ARC's max goes to 0:51, 2:55 and 5:05 at the three paces, above pumasi's in every case.
  Kept to the desktop's cpu budget as pumasi is, ARC's tail is at or above pumasi's in 4 of 6 cases; at 15–25 s it is still lower in max (3:36 against 3:42, 2:18 against 2:26), and lower in p90 with native boot times (1:31 against 1:34). Scheduled last instead, pumasi's p90 and max are both at most ARC's in 2 of 6.
  That pumasi stops placing on a host under cpu pressure, and ARC does not, was not run on its own.
  Placing a job that can run anywhere off the one host another class can use (the build class's server) was tried and reverted, measured before measured cores were taken in. Among servers, one that is no other class's only home came first, and a job that would leave the pinned class no room for its next job went after every other host, desktops included. It moved the build class's own p90 (3:37 → 3:30 at 15–25 s), but at 15–25 s pumasi stayed behind ARC by 18–21 s in max, no variant took more than 11 s off it (3:42 → 3:31), or more than 5 s with native boot times, and the median got worse at 25–40 s and 15–25 s. In a flow where every host is full, whichever host a job takes, the room left is the same; that is the reason this document gives, though it was not measured on its own. Warm runners kept the old ranking, and ranking hosts by their free share was not tried.
- The Mac: on default runners its jobs start at once (0:00–0:01) since the Mac is lightly loaded. On pumasi the median is 0:01 at the two quieter paces (a warm runner now fits beside a running job, its cores counted as measured) and 0:05–0:07 at 15–25 s; p90 0:06–0:09, a runner's boot. What the hybrid costs is two systems to run, not wait.
- Idle room: an ARC pod holds its requests only while it boots, so on the Linux hosts ARC holds 4–8G without a job, pumasi 22–46G (most of ARC's 12–18G in all is the Mac's two default runners standing idle). pumasi's are in room no waiting job wants, and give way (see `warm` above).

**When the jobs change.** ARC's requests tuned before the change, like `fixed-per-class` above, with a limit and without one, and tuned again knowing the change. Pushes every 35–55 seconds, mean of 40 seeds, per run. Wait median / p90 / max; jobs killed at the limit (reruns counted) / failed for good / minutes the killed runs had run; seconds some host's jobs used more than its room, and in how many of the 40 runs:

| Change | ARC, limit = request | ARC, no limit | ARC, tuned again | pumasi |
|---|---|---|---|---|
| None | 0:09 / 0:10 / 0:16 | (same) | (same) | 0:01 / 0:09 / 0:23 |
| Jobs 30% bigger | 0:09 / 0:10 / 0:14, **83 killed, 41 of 124 jobs failed, 51 min lost** | 0:10 / 0:32 / 1:48, **a host over its room for 166 s (38 of 40 runs)** | 0:15 / 1:40 / 3:46 | 0:09 / 1:32 / 3:34, nothing killed, **a host over its room for 4 s (1 of 40 runs: 174 s)** |
| Heavy jobs every time | 0:10 / 1:01 / 2:00 | (same) | (same) | 0:10 / 1:23 / 2:31 |
| New 5–7G job | 0:09 / 0:10 / 0:23, **36 killed, all 18 of the new jobs failed, 12 min lost** | 0:09 / 0:11 / 0:34, 4 s over (8 of 40 runs) | 0:15 / 0:45 / 1:36 | 0:09 / 0:31 / 1:19 |
| Nightly | 0:21 / 2:10 / 3:40 | (same) | (same) | 0:17 / 2:41 / 3:42 |

At 25–40 seconds: jobs 30% bigger, the same 83 killed and 41 failed with a limit, 279 s over a host's room without one (in all 40 runs; pumasi 4 s, the same one run); the new job, 18 failed with a limit, 30 s over without one (26 of 40 runs).

- A change in size is what breaks a request written by hand. With limit = request, a third of the jobs failed when every job grew 30%, and every run of a new job too big for its class's request failed. Its waits look short because the killed jobs left. Without a limit, the hosts went over their memory, which on a real host means swap or the kernel's OOM killer choosing a process.
- pumasi killed nothing, with nobody changing a number, and went over a host's room in one run of 40 (see above: the spare host, 174 s, 104% of its room). With jobs 30% bigger it waited p90 1:32 and max 3:34, against 1:40 / 3:46 for ARC tuned again (3:45 / 6:05 against 4:07 / 6:19 at 25–40 s): shorter than ARC after someone noticed and retuned, as it is for the new job (max 1:19 against 1:36).
- A change in frequency (heavy jobs every time, nightly) does not hurt ARC: a pod per job follows the flow, as pumasi's runners do. There ARC's p90 and max were lower than pumasi's (2:00 against 2:31 with heavy jobs). What fixed runners suffered there (a 20-minute line for per-class) comes from their fixed count, which neither ARC nor pumasi has.
- The full tables are printed by `go run ./internal/race/cmd`: the comparison last, the drift table with ARC's rows before the lab table.

## How hosts join

**The host opens the connection to the controller.** That is the only path. The controller opens one `listen` port, and the agent opens no ports.

- **One connection.** The host connects over TLS and opens several streams on it (yamux). The controller calls the agent's HTTP contract (`/v1/snapshot`, `/v1/runners`) over those streams.
- **When it drops, the host dials again**, backing off from 1 second to 30 seconds. Keepalive every 10 seconds; after 20 seconds with no answer, both sides drop the connection. While the controller is down, runners and jobs keep running.
- What the **invite line** does: fetches the binary for its OS from the controller into `~/.local/bin/pumasi`, runs the checks before joining, and brings the agent up as a service of that user.
  The host states only its name, budget and kind (defaults: hostname, no cap = whatever is free, desktop for Mac, Windows and Linux with a graphical session).
- **`hosts: - ssh: X`** has the controller do the same: it logs in over ssh and runs the invite line with that host's name, budget and kind (the script goes on stdin).
  ssh is used only then, and when `down` cleans up that host while it is not connected (running `pumasi leave`). If that host's agent keeps failing to connect, the invite line is run again every minute.
- **Keeping versions in step.** A host states its version (the binary's sha256) when it joins. If it differs, the host fetches the controller's version, checks the sha, and replaces itself and runs that. Runners are not touched.
  If it can't replace itself, it says why and joins with the old version, and an `agent version` incident opens.

### How each side trusts the other

- The controller makes a TLS key and certificate on first start (`join.key`, `join.crt` in the state directory).
- **Host → controller**: the invite line carries the certificate's public key fingerprint (`--pinnedpubkey`). The agent also connects only with that fingerprint. The host runs the images it is told to, so this check is needed.
- **Controller → host**: the invite token. A new one is made for each `pumasi invite`, by default for one host and one hour. It goes in the environment (`PUMASI_TOKEN`), not an argument, so it doesn't show in the process list.
  When joining, the host makes its own id and secret and sends them, and the controller stores only the hash (`hosts.json`). After that, connections use the id and secret.
- **A host that already joined can join again without a token** (to change its name, budget or kind). The token's one-time limit applies only to new hosts.
- Names in the config's `hosts:` are reserved. A host can join under such a name only with the token the controller gave that host.
- The `listen` port accepts only joining, binary downloads and sessions. The dashboard and status listen on loopback only.
- **Keeping credentials apart from jobs**: the GitHub token and `join.key` are only on the controller machine, and hosts get only one runner's JIT config. This separation breaks the moment a job can run as the controller's user:
  when the host is the controller's own machine and the runner is a process of that user (or a process of a user who can use docker, a privileged container, or a container that mounts the state directory).
  The agent puts a hash of the boot id and the user id in its snapshot, and when they match the controller's own, the controller warns with the class and the reason. Why it does not block, and the key that turns the warning off: the guide's [Security model](guide.md#security-model).

### What differs by OS

| | Linux | Mac | Windows |
|---|---|---|---|
| Invite line | sh | sh (the same line) | PowerShell |
| Checks before joining | docker, cgroup v2 | fetching the runner release, disk, login session | same |
| What keeps the agent running | systemd user unit (with linger) | LaunchAgent `dev.pumasi.agent` | HKCU `Run` value: a supervisor process started at logon |
| When that is not possible | a process that restarts itself (does not come back after a reboot; it says so when joining) | same (a Mac where no one is logged in to the screen) | — |
| Version update | exec with the same pid | exec with the same pid | swaps the file and exits → the supervisor starts the new version |

The agent on Mac and Windows runs in **the logged-in user's session** because of jobs: signing uses that user's keychain, and browser tests use the screen. That is why on Windows it is not a service (session 0).
A Windows host joined from an ssh session loses its agent when that session ends. Join from a window on that machine.

### Removing a host

- `pumasi leave` on the host: removes the agent, runners (containers, native runners' scopes, the image for inner docker), `~/.cache/pumasi`, the runner root, the binary and the service, and tells the controller.
  If runners are up, it lists them and refuses (`--force`).
- `pumasi down`: has the connected hosts do the same and deletes the scale sets. For a host that is not connected: if it is in `hosts:`, `leave` is run over ssh; if it joined on its own, pumasi says "run `pumasi leave` there".
- Runners of a host the controller has forgotten are closed in the ledger with `host … is not configured`.

## Runners

A runner ends after one job. Its work directory and tool cache belong to that runner too.

| | docker (Linux default) | native — Linux | native — Mac | native — Windows |
|---|---|---|---|---|
| Runner | container | a process in a systemd user scope | process group + tracking of descendants | a named Job Object |
| Limits (host protection, the class's `limit`) | cgroup: memory (CPU too if `limit` is set) | same (`MemoryMax`, `CPUQuota`, swap 0) | **none** | Job Object: allocations past it fail |
| Over the limit | only that process dies, and an OOM incident | same | — | counts the refusals, the same incident |
| Over the estimate | nothing happens: the next run is placed bigger | same | same | same |
| Metrics | cpu seconds, memory peak, I/O, pressure (PSI) | same (io only on hosts with delegation) | cpu seconds, memory peak (5-second samples) | cpu seconds, memory peak, I/O |
| Cleaning up leftover children | container removal | `cgroup.kill` | SIGTERM → SIGKILL to the group, children that escaped it are tracked too | Job end |
| If the agent dies | the runner keeps running; a new agent adopts it and the metrics continue | same (the scope belongs to systemd) | same | same (within the same logon session) |
| The host's files | not visible (only what `mounts` adds) | all visible | all visible | all visible |

- **The agent knows first whether a runner got a job.** It reads the `Running job` line in the runner's output and reports busy (GitHub's message comes about 30 seconds later).
- **Runner environment** = the agent's environment (native; names that look like credentials are dropped) or the image's environment (container) + the class's `env`. Native runners get `path` in front of `PATH`. `env` wins.
  `{runner}` in a value is that runner's directory (native: `<runner root>/<name>`, container: `/home/runner`). Other variable references (`$PATH`) are not expanded, which is why `path` exists.
  The agent's environment is what the service manager gives it: Mac's LaunchAgent only the `PATH` at join time, Linux's systemd user unit the user manager's defaults.
- **The JIT config is passed in an environment variable** (arguments show in `ps`). Anything in the agent's environment that looks like a credential (`*TOKEN*`, `*SECRET*`, `PUMASI_*`) is not passed to runners.
- **The runner version** is the tag of `image` (`ghcr.io/actions/actions-runner:2.338.2`). Containers use that image. Native runners read the version number from the tag and fetch the release of the same version
  once (`~/.cache/pumasi/dist`, unpacked only after its sha256 matches the digest of the GitHub release). **If the tag is `:latest`, native runners cannot start.** The runner's self-update is off, so people bump the version.

### Giving a container runner parts of the host

- **`mounts`**: attached at the same path with `docker run --mount type=bind` (`:ro` = read-only; docker does not create a missing path as root).
  The host answers which of the asked paths it has, and the class is placed only on hosts that have them all. Otherwise `no host has /srv/ci-cache`. Making them writable for the user inside the container (`runner`, uid 1001) is the host's job.
  Written on a native class, nothing is attached (it is already visible); it only picks the hosts to place on.
- **The work directory goes inside the first writable mount** (`<mount>/.pumasi-work/<runner>`, removed at the end). Between the container's overlay and a mount, and between different mounts,
  `link()` fails with `EXDEV`, so the hard links of pnpm, uv and ccache quietly turn into copies. If every mount is `:ro`, it goes inside the container.
- **`docker: inside`**: starts a docker daemon inside the runner container. The job's `docker run`, `services:` and compose land there, so they are inside the class limit and the metrics,
  and the containers, volumes, networks and images the job leaves go away with the runner. There are two costs. The runner container is **privileged**: don't use it for a class that takes unfamiliar repos and relies on container isolation.
  And **images are pulled again for every runner** (the inner store is a volume removed with the runner). Keeping the store between runners would save about 10 seconds per job, but one job's things would be visible to the next, and disk cleanup would need its own rules, so it is not kept.
  The default runner image has no iptables, so each host builds an image with it added, once (`pumasi-inner-docker:<version>`). The job installs the compose plugin. Not allowed on native classes.

### Native runners

- **Linux**: `run.sh` inside `systemd-run --user --scope --unit=pumasi-<runner>`. systemd-run puts itself in the scope and then becomes the runner's shell, so the runner is under the limits before it starts anything.
  A host that can't start them says so itself (no systemd user session, cpu/memory not delegated, linger off, libraries the runner reads missing; it asks `ldconfig -p`). No native class is placed on that host, and the wait reason shows what it said.
  Containers a job starts with the host's docker are outside this cgroup.
- **The runner root is outside the home directory**: Linux `/var/tmp/pumasi-<uid>`, Mac `/Users/Shared/pumasi-<uid>`, Windows `C:\pm\<last part of the SID>`. Job logs don't show the host user's home path,
  and on Windows the path stays short (the 260-character limit). If that place already belongs to someone else, `~/.cache/pumasi/runners` is used.
- **The release is cloned**: APFS clone on Mac, read-only hard links on Linux and Windows (a copy on a different filesystem). Runners share the files, so write permission is removed,
  and if it has come back to writable, it is taken as tampered with and fetched again.
- **What can't be removed is moved aside and reported.** Directories where the job removed write permission get it back and are removed. What that user can't remove, like root's files a job left through a container,
  is moved with the whole runner directory to `<runner root>/.trash/`, and a `leftover` incident states the path and the reason. Removing it is left to people.
- **Mac's free room**: CPU used by others from Mach `host_statistics`, memory from `kern.memorystatus_level`. When the kernel's memory pressure is warning or above, the host closes itself.
- **Windows**: the Job gets a name and the runner's shell inherits the Job handle, so if the agent dies the Job lives on and the new agent reopens it by name. The name is scoped to the logon session, so an agent in another session can't find it.
  `shell: bash` resolves to WSL's bash on a machine with WSL installed, and `shell: powershell` is blocked by the `Restricted` execution policy (`shell: powershell -NoProfile -ExecutionPolicy Bypass -File {0}`). This is how Windows runners behave, not pumasi.
- **Reboots are detected** by the host's boot id (Linux boot_id, Mac `kern.bootsessionuuid`, Windows kernel start time). **Turning Windows off and on with fast startup is not a new boot**: runners that ended then show as `died`, not `rebooted`.

### `{slot}`: places that stay

In a class's `env` and `path` values, `{runner}` is a directory removed with the runner, and `{slot}` is a number. It gives ephemeral runners the **persistent directories** fixed runners kept per runner, such as a home or a gradle home,
as "places only one runner uses at a time" (`HOME: /srv/ci-home/{slot}`).

- The **agent** gives the number: the smallest number not used by the runners of the same class the agent knows on that host. It is a matter within the host, so it is right even if the controller doesn't know,
  and it is stored in the state file with the runner record, so a running runner keeps its number when the agent or the controller restarts.
- A number is released when its runner is **removed**. A runner that finished but isn't removed yet still holds its number: processes it left may still be using that place.
- Native runners create the path up to the element with the number (`/srv/ci-home/3`) if it is missing. What is below it (`.gradle`) is up to the job. Why people aren't asked to create them in advance: how many runners start at once is decided by the host's free room,
  so having people match the number of directories on each host would be one more number that goes wrong. It is the same user creating an empty directory, so no new permission opens. If it can't be created, the runner is not started and the reason is given. It is never removed.
- On container runners only the `env` value changes (mounts are fixed per host).

### `overflow`: taking only what fits

The `maxCapacity` in the request that asks for messages is the cap on jobs assigned to that scale set (running jobs count). By default it is sent as large as possible, so the class takes every job of its labels: that is what makes waits visible and lets jobs be put in line.
A class with `overflow: true` sends its real room instead.

- **Number taken** = jobs held (taken but not yet picked up by a runner + runners running jobs) + how many more can be placed.
  "How many more can be placed" is how many of the largest estimate among the class's last 20 jobs fit in the room left after the placement plan (`Room` in `decide`). If jobs of this class are waiting for room, that many are subtracted.
  Why count with the largest: take one too many, and that job waits here when another runner could have taken it. Take too few, and another runner just takes it.
  A class with no measured jobs counts its next job as an "unknown job" (one per host at the first estimate, then more when 3× is free).
- **When the number changes, it asks again.** GitHub holds a request for about 50 seconds, so to pass on room that freed up or ran out meanwhile, it withdraws the request and asks again with the new number (`measuredPoll`). Messages stay on GitHub until deleted, so a withdrawn request loses nothing.
- **`after`** only pushes the number to 0: while the earlier class has room to place more, the later class sends only the number it holds. There is no way to tell GitHub an order between scale sets, so the order comes from one side not taking jobs.
- **What it does not do.** Send back jobs it took (there is no way to), or hand jobs over at once when the controller is off (while there is no session, GitHub holds a job for 5 minutes and then gives it to another runner, as measured in verified).

### What changes when moving off fixed runners

- Jobs that relied on what was left in the workspace (`clean: false`, `node_modules`) start from scratch every time.
- `setup-node` and `setup-java` download again for every runner.
- The runner name differs every time. Workflows that split cache directories by runner name should split them by class or job name.
- The idle runner count from GitHub's API is always 0.
- Order: start with one label set = one `driver: native` + `hosts:` class (write the old labels in `labels` and workflows don't change) → lift `hosts:` first on classes that pass nothing between jobs → move jobs that don't use the host to container classes.

## People first

A desktop is someone's desk. While that person is sitting there, it takes no new runners. Running jobs are not touched.

- The agent reports only "how many seconds ago was the last keyboard or mouse input". Mac `HIDIdleTime`, Windows `GetLastInputInfo` (readable only inside the user session),
  Linux the `IdleHint` of the logind graphical session. If it is unknown it is left empty, and a host whose signal is unknown is open.
- When a `desktop` host's last input is within **15 minutes**, the host is closed (`in use` in STATE and in the wait reason). Servers are not closed. There is no setting.
- While a person is there, the Mac agent moves runner processes to the background band (`PRIO_DARWIN_BG`). Mac has no way to limit CPU, so this is the only means. It is not done on Linux or Windows.
- CPU and memory used by others are taken out of free room whether a person is there or not.

## Robustness

Three principles.

1. **State can be rebuilt.** The truth is the runners on the hosts (the agents see them) and GitHub. The ledger is restored from those two. The controller may die at any time.
2. **Running jobs are not touched.** The only exceptions are what the user asked for explicitly (`down --force`, `leave --force`, a class's `maxDuration`).
   Every path that removes a runner that is up (idle timeout, boot timeout, a runner not in the ledger, Ctrl-C) **first asks GitHub to delete that runner's registration.** GitHub refuses to delete a runner holding a job,
   so a runner that just got a job and still looks idle is not removed. If refused, the runner is brought back as busy; if GitHub can't be asked, it is not removed that round.
3. **It does not fail silently.** What it fixed on its own and what it couldn't are both recorded as incidents and reported.

An **incident** is a row in the ledger, and the same `key` means the same incident (`host-unreachable/server1`). It is reported when it opens, every 30 minutes, and when it closes. More than three opens and closes within 5 minutes are grouped into one flapping incident.
If sending a notice fails, placement doesn't stop, and the notice is sent again the next round.

| Failure | Detection | What it does | Notice |
|---|---|---|---|
| Controller dies | service manager | restarts and takes the lock → waits for hosts → adopts runners. Missed messages are filled in from snapshots and GitHub job status | `controller is back: was down …, adopted N runners, N jobs finished meanwhile` |
| Agent dies | session lost | the host's service brings it back. Runners stay; metrics are on disk and continue | incident if not connected for over 2 minutes |
| Host connection lost | keepalive or snapshot failure | stops new placement, its runners still count in capacity, reconciled from the snapshot when it is back | incident past `hostLostAfter` (2 minutes) (with the reason it dropped), cleared when back |
| Host reboot | the boot id changed | closes its runners as lost and deletes their registrations. Jobs that were running are infrastructure failures | incident + list of lost jobs |
| Runner fails to start | `provisionTimeout` (3 minutes), early exit | asks to delete the registration, then removes it and places again | quarantine after 3 in a row on the same host |
| Host quarantine | 3 boot failures in a row | stops new placement, checks every 5 minutes, back when it passes | on quarantine and on return |
| Runner dies mid-job | exit code ≠ 0 with no job completion | deletes the registration (retrying until GitHub lets go). Infrastructure failure | incident + job, host, exit code |
| Memory limit | cgroup `oom_kill`, Job Object refusal | not rerun. That job's next estimate goes above the limit; past a class's hard `limit` it is held at the limit (room past it would only be held: the job is killed there anyway), and Explain says to raise the limit | `hit the memory limit that protects the host` or `hit class <class>'s memory limit` |
| Job waits long | first seen + `waitAlert` (10 minutes) | keeps re-evaluating | incident + reason, cleared when it starts |
| Job runs long | the class's `maxDuration` | stops the runner, only if set | incident the moment it passes |
| Low disk | free space on the fullest filesystem runners live on < `diskMinFree` (10%), see "Where disk is measured" below | stops new placement, cleans up finished pumasi containers and unused runner images | incident, cleared on recovery |
| Files that can't be removed | when removing a runner | moves the runner directory to `.trash/` | `leftover` incident |
| GitHub API failure | call error | retries with backoff. Stops on 401/403 | incident after 2 minutes, at once for 401/403 |
| Ledger corrupt | on open, integrity check | moves it aside and starts with an empty ledger, restored from snapshots and GitHub | incident (history is lost) |
| Orphan runner | a pumasi runner not in the ledger | removes only those whose registration deletion was accepted | log |
| Two controllers | state directory lock | the second exits at once | one error line |

**Reruns**: if the cause of a failure is on our side (host reboot, runner killed from outside), with `rerun: 1` the run's failed jobs are rerun once (default 0 = report only).
Code failures, memory limits and runs past `maxDuration` are not rerun.

**Notices**: `notify.webhook` (a JSON POST; for a Slack or Teams incoming webhook, in that format) or `notify.command` (the same JSON on stdin). `level`: `problem` (default) · `recovered` (also what it fixed on its own) · `all`.

**The controller's absence**: the controller cannot report its own death. The hosts know: their connection does not come back. So the hosts report it.

- **Only two.** If every host said the same thing in the same minute it would be noise, and hosts don't know each other (they all dial only the controller), so they can't agree on who already spoke.
  So the controller picks in advance which hosts speak: two of the connected hosts (servers first; a host once picked stays picked while it is connected), the first after `away`, the second after twice that.
  With only one, nothing would be said when that host goes down with the controller. The second one's message is not a repeat but a confirmation from another place.
- **The webhook URL goes only to those two** (`PUT /v1/away`, on every connection and when the picks change). The other hosts get an empty value. `notify.command` is not sent: there is no reason to run a command of the controller machine on a host.
- **Once each.** The host keeps "spoke" and "since when" in a file (`away.json`). If the agent restarts meanwhile it doesn't speak again, and the all-clear on return goes where it spoke (even if the picks changed meanwhile).
  An absence that was never delivered has no all-clear either.
- Time is measured as time the agent was awake. A laptop host waking from sleep is not an absence.

The rows of the failure table are triggered on real hosts by `make chaos` (`scripts/chaos.sh`).

## Operation

- **State directory** `~/.local/state/pumasi/`: the ledger (`pumasi.db`), the event log, the TLS key, joined hosts, invite tokens. One controller per directory.
- **Dashboard**: one page the controller serves on loopback (built from `ui/` and embedded in the binary, so a build needs Go alone). It reads `/api/state` and `/api/jobs` every 3 seconds, `/api/series` every minute, and the CI watch's trend only while it is on screen. Anyone can read; writes (expedite, mode, runtime rules) are taken only from loopback when no `dashboardToken` is set, and, once one is, only from requests carrying it, loopback included, since a tunnel or a proxy arrives from loopback too (guide.md, "Dashboard"). `/metrics` is for Prometheus.
- **Host columns of status**: `SEEN` (last answer), `RTT` (snapshot round trip), `AGENT` (the agent's version), `LAST DROP` (why it last dropped: `keepalive timeout`, `connection reset`, `agent exited`).
- **`diskMinFree`**, default 10%. A machine whose disk is always full (a laptop) used as a host hits this value and gets no runners; the incident says so. It can be lowered in the config.
- **Where disk is measured.** The agent measures every filesystem runners live on: docker's data root (docker driver), the agent's directory, the native runner root (when the host can run native runners), and, for each runner there now (started or adopted), its work directory (the class's `work`; for container runners, the one recorded in its label) and its `{slot}` directories (`{slot}` in `env` and `path`, e.g. a per-slot `HOME`). A directory that doesn't exist yet is measured at the parent it would be created in.
  The same filesystem (device number; volume on Windows) is counted once, and **the one with the lowest free ratio** is reported (on a tie, the one with fewer bytes free). That path goes along as `diskPath`, so close reasons and incidents say where, like `disk 2% free on /nvme/ci/work/1`.
  Why: in a real case, the agent directory was on a large HDD (81% free) and the runners and work directories on an NVMe that was 98% full (6.5G), but the agent measured only the HDD and kept placing.
  Other paths set only through `env` (a `HOME` without a slot number, and so on) can't be known and are not measured. While there are no runners, the work directory is unknown; that disk is included from the samples after the first runner starts. Native runners started by an agent of an earlier version have no directory in `pumasi.json`, so they are left out until they end.

### Keeping the controller running

`pumasi service install` hands `up` to the service manager. There is no new mechanism: `up` adopts everything when it comes back after dying, so the only instruction needed is "restart it when it dies".

- **As a user service** (systemd user unit, LaunchAgent). No root is needed, and everything the controller uses (the state directory, ssh keys) belongs to that user.
  The costs differ by OS: on Linux with linger off, it stops at logout and doesn't start at boot (`install` and `status` say so). Mac's LaunchAgent runs only while that user is logged in to the screen.
- **The token is one file** (`<state directory>/github-token`, 600). Units and plists sit where anyone can read them, so it is not written there. `up` reads this file when the environment variable is absent, and after reading removes the variable from its own environment (so ssh and notify commands don't inherit it).
  The file is created as 600 from the start. A file in a mode others can read is not used: a hand-made file left like that is the most common accident.
- **`Restart=always` / `KeepAlive`**: `up` exits with 0 on a signal, so with "only on failure", a controller someone stopped by mistake would not come back. The only way to stop it is `service remove`.
- Mac's `ProcessType` is `Interactive`. Without it, launchd may push CPU and IO back on a busy machine.
- A dead controller's message session is released on GitHub's side after 30–90 seconds. Only the dead process knows the session id, and the library has no way to close someone else's session, so the restarted controller waits, asking again every 15 seconds.

## What it does not do

- A relay through NAT. Hosts must reach the `listen` address.
- Hosts choosing classes or images.
- Buttons on the web to join or remove hosts, or a per-class cap on runners.
- Stopping running jobs to make room (an expedited job also waits for running jobs to end), or placing while ignoring the estimated size (the only exception is a size no host can lend: it is placed alone on an empty host).
- Moving jobs to another host, or stopping running jobs because a person came back.
- Keeping tool caches or docker image stores between runners.
- VM drivers (Tart, microVMs), CI systems other than GitHub, or creating cloud instances.
