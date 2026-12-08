#!/usr/bin/env python3
"""LPT-balanced multi-process sharder for Go compiled test binaries.

Partitions `-test.list ^Test` across `runner_shards * workers` buckets using
Longest-Processing-Time-first (LPT) greedy bin-packing so heavy tests are spread
evenly, then executes the selected runner shard's `workers` sub-shards in
separate OS processes (isolating MyGo 1.0's single-threaded reactive runtime).
"""

import argparse
import concurrent.futures
import os
import re
import subprocess
import sys
import time

# Measured durations (seconds) of the slowest post-shoot() tests in
# internal/app on MyGo 1.0 so LPT bin-packing spreads heavy tests evenly across
# all runner x worker buckets. Unlisted tests default to DEFAULT_WEIGHT.
TEST_WEIGHTS = {
    "TestARelayIsSetUpStepByStep": 6.7,
    "TestSessionView": 5.4,
    "TestMovingFromTheFactoryPageOpensTheCopy": 5.2,
    "TestAGatewayWithoutAScratchFolderLeavesTheStartPageWithTheReason": 5.1,
    "TestOpeningASessionPutsTheFocusInTheComposer": 5.1,
    "TestAMovedAutomationListsTheRunsOfItsUUID": 5.1,
    "TestAnInstalledUpdateRestartsOnlyWhenIdle": 5.1,
    "TestALinkThatIsNotAGatewayOrWhoseTokenIsRejectedChangesNothing": 4.0,
    "TestSessionCreditsComeFromTheRequestLog": 3.8,
    "TestANarrowWindowPutsTheSidebarInADrawer": 3.4,
    "TestABackgroundScriptShowsAndWakesTheSession": 3.3,
    "TestAMessageSentMovesTheSessionUp": 3.0,
    "TestTheSidebarSlides": 2.8,
    "TestTheKeyPoolRingBesideSettingsOpensUsage": 2.7,
    "TestSettingsListsTheRememberedComputersAndSwitchesInOneClick": 2.3,
    "TestSettingsGeneralSwitchInEachTheme": 2.3,
    "TestTurnRailLoadsAnOlderMessage": 2.2,
    "TestTurnRailJumpsToAMessage": 2.1,
    "TestShowWorkstreamsOffHidesTheGroup": 2.1,
    "TestSubagentMenuAndTrail": 2.1,
    "TestTheModelPickerOpensOnTheFavorites": 2.1,
    "TestTheCornerCardOffersTheUpdate": 2.1,
    "TestTheAboutRowWalksTheUpdate": 2.1,
    "TestRemoteAccessPairsAPhone": 2.1,
    "TestReleaseNotesAndSkipThisVersion": 2.1,
    "TestALongTranscriptStaysCheap": 2.0,
    "TestAFrameOverALongHistoryStaysCheap": 1.5,
}
DEFAULT_WEIGHT = 0.35
SAFE_NAME_RE = re.compile(r"^[A-Za-z0-9_]+$")


def list_tests(binary: str, cwd: str) -> list[str]:
    out = subprocess.check_output(
        [binary, "-test.list", "^Test"], cwd=cwd, text=True
    )
    tests = [line.strip() for line in out.splitlines() if line.strip()]
    if not tests:
        sys.exit("::error::no view test was listed")
    odd = [t for t in tests if not SAFE_NAME_RE.match(t)]
    if odd:
        sys.exit(f"::error::unexpected test names: {', '.join(odd)}")
    return tests


def partition_lpt(tests: list[str], total_buckets: int) -> list[tuple[float, list[str]]]:
    # Sort deterministically: heaviest first, tie-break by name.
    ranked = sorted(tests, key=lambda name: (-TEST_WEIGHTS.get(name, DEFAULT_WEIGHT), name))
    buckets: list[list[str]] = [[] for _ in range(total_buckets)]
    loads = [0.0] * total_buckets
    for name in ranked:
        idx = min(range(total_buckets), key=lambda i: (loads[i], len(buckets[i]), i))
        buckets[idx].append(name)
        loads[idx] += TEST_WEIGHTS.get(name, DEFAULT_WEIGHT)
    return [(loads[i], buckets[i]) for i in range(total_buckets)]


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, help="Path to compiled Go test binary")
    parser.add_argument("--cwd", default=".", help="Working directory for running tests")
    parser.add_argument("--shard", type=int, required=True, help="1-based runner shard index")
    parser.add_argument("--of", type=int, required=True, help="Total runner shards")
    parser.add_argument("--workers", type=int, default=1, help="Concurrent sub-processes inside this runner")
    parser.add_argument("--timeout", default="5m", help="Per sub-process -test.timeout value")
    parser.add_argument("--extra-args", default="", help="Extra flags passed to the Go test binary (use --extra-args=... or pass after --)")
    parser.add_argument("--check", action="store_true", help="Verify full partition coverage without running tests")
    parser.add_argument("passthrough", nargs="*", help="Extra flags after -- passed to the Go test binary")
    args = parser.parse_args()

    if args.of < 1 or args.workers < 1 or not (1 <= args.shard <= args.of):
        sys.exit(f"::error::invalid shard/workers: shard={args.shard} of={args.of} workers={args.workers}")

    tests = list_tests(args.binary, args.cwd)
    total_buckets = args.of * args.workers
    buckets = partition_lpt(tests, total_buckets)

    # Invariant: union of all buckets equals exact set of tests, zero duplicates.
    assigned = [t for _, b in buckets for t in b]
    if len(assigned) != len(tests) or set(assigned) != set(tests):
        sys.exit("::error::sharding invariant failed: mismatch between listed and assigned tests")

    if args.check:
        for i, (load, b) in enumerate(buckets):
            runner_idx = (i // args.workers) + 1
            worker_idx = (i % args.workers) + 1
            pat = "^(" + "|".join(b) + ")$"
            re.compile(pat)
            print(f"runner {runner_idx}/{args.of} worker {worker_idx}/{args.workers}: {len(b):3d} tests (est {load:5.1f}s)")
        print(f"verified {len(tests)} tests across {args.of} runners x {args.workers} workers = {total_buckets} buckets")
        return 0

    start_idx = (args.shard - 1) * args.workers
    my_buckets = buckets[start_idx : start_idx + args.workers]
    extra = [tok for tok in args.extra_args.split() if tok] + list(args.passthrough)
    my_count = sum(len(b) for _, b in my_buckets)
    print(
        f"shard {args.shard} of {args.of}: {my_count} tests across {args.workers} process(es) "
        f"(extra={extra or 'none'})",
        flush=True,
    )

    t0 = time.monotonic()

    def run_worker(item: tuple[int, float, list[str]]) -> tuple[int, int, float, float, int, str]:
        w_idx, est, bucket = item
        pattern = "^(" + "|".join(bucket) + ")$"
        cmd = [args.binary, "-test.timeout", args.timeout, *extra, "-test.run", pattern]
        started = time.monotonic()
        res = subprocess.run(
            cmd,
            cwd=args.cwd,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )
        return w_idx, len(bucket), est, time.monotonic() - started, res.returncode, res.stdout

    work = [(w_idx, est, bucket) for w_idx, (est, bucket) in enumerate(my_buckets, start=1) if bucket]
    failed = False
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(work) or 1) as pool:
        results = sorted(pool.map(run_worker, work), key=lambda r: r[0])

    for w_idx, count, est, elapsed, rc, out in results:
        status = "PASS" if rc == 0 else f"FAIL (rc={rc})"
        print(f"  worker {w_idx}/{args.workers}: {status} ({count} tests, est {est:.1f}s, actual {elapsed:.1f}s)", flush=True)
        if rc != 0:
            failed = True
            print(f"--- worker {w_idx} output ---", flush=True)
            print(out, flush=True)

    print(f"shard {args.shard}/{args.of} total wall-clock: {time.monotonic() - t0:.1f}s", flush=True)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
