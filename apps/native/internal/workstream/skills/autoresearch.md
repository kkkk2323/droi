---
name: autoresearch
description: Autoresearch improves a measured metric by experiments against a baseline, in a Droi Workstream. Use when the user runs /autoresearch, asks a Workstream to make a number better by trying changes, asks to continue a run or start the next one, or when a message from the orchestrator tells you to load it.
---

# Autoresearch

An autoresearch run is one task of a Droi Workstream. It makes a measured metric better by trying one change at a time against a baseline, and keeps only what the measurement proves.

Find your part first:

- **You lead a Workstream** (you have `spawn_agent`): follow "The run". You have no shell and edit no code, so agents do every change and every measurement, and you decide.
- **You are an agent of a Workstream** (your work arrives headed `[From orchestrator]`): follow "For an agent".
- **Neither**: tell the user that autoresearch runs in a Workstream and that New Workstream has a Research starter. Stop there.

## The run

1. **Agree the contract.** Read the request and the repository first, then ask the user only what they leave open:
   - the metric, which way is better, and its `goal` (a target) or `limit` (a bound every kept result must hold);
   - the command that measures it, and how many repeats;
   - what may change, and the frozen paths: the scorer, the harness, the tests and the fixtures;
   - the cap: wall-clock time and number of experiments (see "Budget");
   - `approval` (you propose, the user picks) or `autonomous` (you pick), and whether to go on after the goal is reached or the ideas run out.

   Done when the user has agreed it. Then create one task for the run, set it `in_progress`, and put each answer in its notes with the line `Continue: load the autoresearch skill.`

2. **Write the playbook.** `autoresearch/playbook.md` in the shared folder holds the contract: the goal; each metric with its direction, `goal` or `limit`, and which one ranks results; the measuring command and repeat count; how a crash, a timeout, a retry and a missing item count; the frozen paths; the cap. Read the playbook below that fits the metric (exact measurement, or a proxy or sample) and add what it asks for.

3. **Audit the measurement, then take the baseline.** Have an agent:
   - run the command twice on unchanged code and compare: a result that moves by itself, a warm cache against a cold one, a broken fixture and a leak from the answers into the inputs are found here;
   - answer one question in writing: "How could a change beat this metric without doing the real work?" Every credible answer becomes a frozen path or a check that runs with every measurement;
   - time one small pilot at the real scale and concurrency before any long measurement;
   - measure `E-00`, status `baseline`: repeats on unchanged code give `value` and `noise`. Its notes hold the samples, the machine and the commit.

   Done when `E-00.json` exists, is linked to the task, and its noise is a measured number.

4. **Diagnose, then propose.** A change guessed from the total score is a coin toss. Have an agent profile the baseline, or sort its failures by their first error, and say where the metric is lost. Then write each idea in `runs/<task id>/ideas.md` with:
   - one lever: the single cause it changes;
   - the evidence: a recorded value, a log line, an item;
   - its ceiling: "removing all of X moves the metric by at most Y". Drop an idea whose ceiling is inside the noise;
   - what result would prove it wrong;
   - how it is tested, and its keep bar.

   Prefer the idea that removes or simplifies. About four ideas in five build on what was kept; the fifth breaks an assumption all of them share. A discarded idea comes back only when a later kept result removes the reason it was discarded.

   In `approval`, show the ideas in groups and wait. In `autonomous`, take the best ceiling for its cost.

5. **Run experiments.** For each chosen idea, write its experiment file with status `queued`, link it to the task, and set it `running` when you hand it over. Hand it with `spawn_agent` or `send_message`, passing the task's id, and say in the message: load the autoresearch skill, the experiment's id and file, the commit to branch from (the best verified one; `E-00`'s at the start), and the keep bar. Give one agent one direction and keep sending it that direction's experiments. Keep two or three directions going when the computer takes it, and act on each report as it arrives.

6. **Decide.** Read the agent's diff and its output yourself, then judge against "Keep bar". Write `kept` or `discarded` and, for a kept one, its `rank` (1 is best) in the experiment file; for a discard, the reason in its notes. Update `ideas.md`. The next experiment branches from the best verified commit. To join two kept lines, have an agent apply one line's commits on the other and measure the result as its own experiment; drop the commits that add nothing.

7. **Report**, as "Reports" says: at the end of each round, when something blocks you that only the user can clear, and when asked.

8. **Go on or stop.** Stop when one of these holds: the goal is reached on a full measurement; every open idea's ceiling is inside the noise or below its cost; the cap leaves no room for one more safe experiment; the user stops the run. Ending with nothing kept, or with the finding that the goal cannot be reached, is a good result. To close: post the final report with the reason in the chat and in the task's notes, set experiments still `queued` or `running` to `discarded` with the reason, and set the task `done`, or `canceled` when nothing was kept. Otherwise return to step 4.

"Continue" picks a run up from the task's notes, the experiment files and `ideas.md`, at the first step whose result is missing. An experiment still `running` may have an agent at work: look with `list_agents` before you start another.

After two crashes or failed checks in a row, stop guessing: have the agent read the whole log and build the smallest case that fails. After three to five results in a row that were not kept, step back: write what was learned, look for overfitting, and try a direction built differently, with a new agent when the old one keeps returning to the same idea.

## Keep bar

- **Clear the noise.** A result counts when it beats the baseline by at least twice the measured noise, or wins every one of three or more paired runs taken in turn with its parent. Inside one to two times the noise it is not "no difference": it is unmeasured, so add samples to both sides.
- **Hold every limit.** Each `limit` is measured on the full measurement and held. A limit that failed, timed out or was not measured means `discarded`.
- **Same measurement.** Measure as `E-00` was measured. A change to the measurement itself starts a new run with a new `E-00`.
- **The objective stays whole.** The goal is not made smaller, a limit is not relaxed, an assertion is not weakened and the scorer is not edited to let a change pass.
- **Simpler wins ties.** A result inside the noise with less code is `kept`. A small gain that adds brittle code, or that names the measured items, is `discarded`.
- **Doubt a big win.** A jump above 20%, or a perfect score, is audited at once for a leak, skipped work or rows dropped without a word, before anything builds on it.
- **Broken is not bad.** Count crashes and infrastructure errors apart from the score, unless the playbook scores them.
- **Small gains are real.** Do not invent a wide margin that throws away a true 1 to 3% gain; such gains add up.

## Budget

Droi does not tell you what a run has spent, so cap what you can count: wall-clock time and the number of experiments. Say so when you agree the cap, and leave `cost_usd` out of experiment files unless an agent measured the cost. The cap covers you and every agent together. Before a long or repeated measurement, size it from a timed pilot, run it under a time limit of about twice the pilot's projection, and do not start what cannot finish inside what is left. Keep room to stop cleanly. With a cap, `runs/<task id>/budget.md` holds each experiment's time and the total against it.

## Autonomy

In `autonomous`, work the user can undo goes ahead inside the contract: branches, measurements, analysis, the run's files. These wait for the user in every mode: the first agreement, a change to the contract (metric, scorer, limit, cap), opening or merging a pull request, a deployment, a write to an outside service. While one of them waits, do only work that does not depend on it, or end your turn.

## Files

All in the shared folder, written with `write_shared_file`.

- `autoresearch/playbook.md`: the contract. It outlives runs; change it only with the user.
- `runs/<task id>/ideas.md`: each idea, its evidence and ceiling, and its state: `open`, `kept: <id>`, `discarded: <id>` with the reason, or `declined`.
- `runs/<task id>/budget.md`: when there is a cap.
- `experiments/<task id>/<id>.json`: one for each experiment, `E-00` included.
- `logs/<task id>/`: long output, profiles and per-item results, linked from the experiment that made them.

Link each experiment file to the task as soon as it exists: `update_task` with `add_links: [{"type": "experiment", "value": "experiments/TASK-1/E-02.json"}]`. The Tasks tab shows only linked experiments.

One writer at a time: you write an experiment's file until you hand the experiment over and again after its report; its agent writes it in between.

## Experiment file

The id is the file's name: `E-00` for the baseline, then `E-01`, `E-02`. A next run is a new task and starts again at `E-00`.

```json
{
  "id": "E-02",
  "title": "Build the test binary once",
  "status": "kept",
  "hypothesis": "Each of the 9 packages links its own test binary; linking is about 55 s of the 96 s suite (ceiling: -57%).",
  "change": "Link one binary for all packages and run each package from it.",
  "metrics": {
    "suite_s": {
      "label": "Test suite",
      "unit": "s",
      "direction": "min",
      "baseline": 96,
      "value": 58,
      "delta": -39.6,
      "noise": 2.5,
      "goal": 60,
      "decimals": 0,
      "key": true
    },
    "tests_run": {
      "label": "Tests run",
      "direction": "max",
      "baseline": 1412,
      "value": 1412,
      "delta": 0,
      "limit": 1412,
      "key": true
    }
  },
  "rank": 1,
  "notes": "Method: whole suite, 3 samples one after another, against E-00. Bar: suite_s at most 91 s (twice the noise) with all 1412 tests run. Kept: suite_s fell 38 s, as linking went from 55 s to 7 s.",
  "links": [{ "type": "document", "value": "logs/TASK-1/E-02.md" }],
  "created_at": "2026-12-18T10:12:00Z"
}
```

- `status`: `queued`, `running`, `kept`, `discarded`, or `baseline` for `E-00`.
- Every file of a run carries the same metrics with their whole definition; `baseline` and `noise` are copied from `E-00`. `direction` is `min` or `max`.
- Write measured values only. Leave out a `value` that was not measured and say why in `notes`.
- `delta` is the percent change from the baseline; for a metric whose unit is `percent` it is the change in percentage points. Leave it out when the baseline is 0, unless the unit is `percent`. The units `usd` and `percent` are shown as money and percent.
- `key: true` marks the columns of the Tasks tab: the ranking metric, each limit, and at most one more.
- Only kept experiments have a `rank`.
- `links` have a task's link form.
- Check before writing that the JSON parses and that `id` is the file's name: the Tasks tab leaves out a file that fails either.

## Reports

Each report stands alone. Lead with the verdict on the goal and the limits. Name each change in plain words, with its `E-NN` in brackets, and give a discard's reason. For every change in a metric say what it is measured against (`E-00`, or the default branch), the absolute change (percentage points for a `percent` metric) and the relative change, or that the relative change is undefined when the base is 0. Say whether the items that moved are the ones the change was meant to move. Mark a partial or screened result as interim. End with the time and experiments used against the cap and what could come next. A table fits one round; keep it compact.

## Shipping

Shipping is the user's choice. When they ask for a pull request, have an agent that took no part in the run:

1. replay the kept changes as clean commits on a new branch from the current default branch;
2. measure that branch and the default branch side by side, as `E-00` was measured;
3. run the tests that fit the change beyond the metric.

When the gain is gone or a check fails, the pull request stays a draft until it is fixed or the user has heard why. The pull request's title, description, commits and comments speak of the repository only: no experiment ids, no shared folder, no run. Then add `{"type": "pr_url", "value": "<url>"}` to the task's links and to the experiment file's.

## For an agent

The orchestrator's message names your experiment, its file, the commit to start from and the keep bar. The contract is `autoresearch/playbook.md` in the shared folder: read it first, with the playbook below that fits it.

1. In your worktree, make the branch `autoresearch/<task id>/<experiment id>` from the commit you were given. Make this experiment's one change on it and nothing else. A branch that was measured stays as it was measured; a fix goes on a new branch as a new experiment.
2. Climb three rungs, and pay for the next only when the one before holds:
   1. a fast test of your own, or the smallest case, that shows the mechanism works, on worst-case and largest inputs as well as the easy ones;
   2. when the full measurement is costly, a screen on the target items and a few items that must not regress. A screened result is interim;
   3. the full measurement, as `E-00` was measured, with at least three samples when the result varies. For a measurement under 5 s, repeat inside the script and take the median.
3. Every agent shares this computer, so measurements that time something run one at a time. Take the lock by making the folder `autoresearch/measuring.lock` in the shared folder (making a folder that exists fails on every system), measure, and remove it, also when the measurement fails. A lock older than the playbook's longest measurement is someone's crash: tell the orchestrator, and leave it.
4. Leave the frozen paths as they are. When the change cannot pass without touching one, that is your finding: report it.
5. Fill in the experiment's file: each measured `value` and `delta`, and in `notes` the method, the samples, the machine, whether the mechanism was seen to work (a cache hit, fewer retries) and what the result suggests next. Leave `status` and `rank` to the orchestrator. Put long output in `logs/<task id>/` and link it.
6. Call `report` with kind `done`: the numbers against the bar, each limit, the branch and commit, and the files you wrote. A question goes to the orchestrator as `blocked`; the user has agreed the contract with it already.

## Playbook: an exact measurement

For a metric measured on the real workload: latency, throughput, build or CI time, memory, compute cost.

- **Pin it.** The playbook names the exact command, the input, the concurrency and the environment. Timings and scratch files stay out of tracked files.
- **Cold or warm.** A fresh process with cleared caches and a warm steady state are two metrics. Match what the real user sees, and compare like with like.
- **Tails.** For a service or a concurrent workload, measure p95 or p99 and the error rate beside throughput.
- **Baseline without a profiler.** A profiler, tracing and sanitizers distort; they stay out of `E-00` and of every reported value.
- **Stages before code.** Time the main stages with a monotonic clock (start-up, I/O, parsing, the core work, output) and record peak memory. A stage that is 12% of the time can give at most 12%. Check more than one input size, so a small fixture does not hide quadratic work.
- **A slow harness first.** When one measurement takes more than about five minutes, time the harness itself: trimming it buys more experiments than any single change.
- **From the profile to the change.** Hot loops and allocations: a better algorithm or data structure, batching, hoisting work out of the loop. I/O and database round trips: batch, fetch only what is needed, add an index, stream. Cold start: load late, reuse built artifacts keyed by their input. Memory and GC pauses: reuse buffers, chunk large inputs, bound caches. Model and network calls: cache what is deterministic, bound the concurrency, send less. Check what each can break: edge cases, ordering and nulls, a cache that should have been invalidated, peak memory on the largest input, rate limits and cost.
- **The same answer.** A faster wrong answer is `discarded`. The output is identical unless the playbook agrees a tolerance, and the check runs on large, empty, skewed and concurrent inputs as well as the benchmark's.
- **End to end.** Count set-up, conversion and cache building. A change that only moves cost from one stage or worker to another is `discarded`.
- **Drift.** Take the median of at least three matched repeats. Drop warm-up runs for a steady-state metric. When the machine's load can drift, alternate the best and the candidate. Record the machine and the day; two machines, or two days, can differ by 20%.

## Playbook: a proxy or a sample

For a metric measured on a benchmark or a sample that stands for the real thing: evals, prompts, agent harnesses, models, ranking, classifiers. A change must hold on what it has not seen.

- **Split before `E-00`.** With enough items, set aside a held-out part (25 to 40%) for the final check and keep the rest for diagnosis and climbing. Items with one root cause stay on one side. With too few items, climb on a small set and confirm the finalists on a larger or separate one.
- **Blind.** Held-out items, their logs and their scores stay out of `ideas.md`, out of prompts that make candidates, and out of agents' messages. The held-out part confirms; it never steers.
- **Freeze the grader.** The grader, the labels and the scoring code are frozen paths.
- **A score is a distribution.** At least three trials or seeds for each item. Decide in the playbook whether a pass means one success in k tries (capability) or k of k (reliability).
- **Paired.** Compare on the same items, the same model version and the same time window. When the item set changed between runs, compare on the items both have, and give the median beside the mean.
- **First error.** Sort the baseline's failures by the first thing that went wrong, not by how the run ended. Count the items that share that error, and check that items without it pass: that is the fix's ceiling.
- **One weakness for each candidate.** Candidates from one parent attack different weaknesses.
- **No memorizing.** A change that names items or fixtures, or fits a rule to single items, is `discarded`.
- **Cached trials.** Before reusing one, check that its flags, environment and time window still match.
- **Finalists.** At most three go to the held-out part, measured beside `E-00`. When none beats it there, say so plainly.
- **Read the outputs.** Before shipping, read a sample of the winner's raw outputs: a proxy score, and a model that judges, can prefer length or format over quality.
