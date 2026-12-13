---
status: accepted
---

# The Key Pool's quota deadlines come from one ledger, judged against what the keys really spend

A key's Standard month is lost at its end, and a week holds a third of it, so a key with much
left loses quota at a weekly reset long before its month ends. Two pieces of code worked that
out, each its own way:

- **Routing** (`keys.quotaDeadlineMs`) moved droid to the key whose quota is lost first, a
  weekly reset included.
- **The Usage page** (`llmusage.MonthlyOutlookForPlan`) listed a key when its month ended within
  7 days, or when resting it for 72 hours and then spending at the 5-hour limit around the clock
  would lose part of it.

On 2026-12-13 they disagreed about a Max key with 95% (732M) left, 16 days from its month's end
and 6 days from its weekly reset. Two weeks fit after that reset, 514M, so 218M had to be spent
before it. Routing counted the key as losing quota in 6 days. The page did not list it: at the
5-hour limit (about 96M a day) 218M takes 55 hours, so its warning was due a day later, three
days before a deadline nobody meets at that speed. The keys had spent 19M to 25M a day, the most
in one day 54M. The page's "use at least 57.4M a day" left that key out; with it the figure was
94M. Its "36.4M will be lost" was the least that could be lost, at the 5-hour limit from that
minute on; at the keys' own pace about 440M was.

We decided:

- **One ledger.** `keys.Outlook` cuts what is left of a live month into its weekly windows, each
  with the most it can carry, and `MonthOutlook.Ledger` turns them into deadlines: by this
  window's end, this much of the month must have been spent, or the windows after it cannot carry
  the rest. That depends on Factory's windows only, not on who spends or how fast. Routing's
  deadline and the page read the same windows, sizes and 5-hour share; the credit sizes moved to
  `keys` and `llmusage` names them from there.
- **The page lists the deadlines of the next 7 days** (`keys.ExpiringWithin`, routing's horizon),
  soonest first: when, which key, how much of it must be spent by then, and the sum over the
  keys. A key whose routing deadline is within the horizon is on the list
  (`TestLedgerListsWhatRoutingMovesTo`).
- **Three verdicts in place of a countdown.** The spend the deadlines need is set against what
  the keys spent, from the quota log, which counts every computer that uses them:
  - *Normal use is enough*: the last 7 days' average meets every deadline. Nothing is flagged.
  - *Speed up*: the average does not, the fastest stretch of the same length in the log does.
    This is the one verdict that turns the menu bar icon: it is the one a person can act on.
  - *More than can be used*: not even that stretch does. No alarm; the page says how much is
    lost at the average.
  With less than a day of log the page shows the deadlines alone.
- **The cycle card reads the same ledger**, over the live months to their ends, so its even pace
  counts the weekly resets too and never names a smaller figure than the list. It is coloured by
  the same verdict: only when the fastest stretch in the log would meet the deadlines.
- **Gone**: the Start soon section and its start-by countdown, the 24-hour, 3-day and later
  buckets, the chips, and the alert at 72 hours of rest.

## Considered Options

- **Forecast from one person's spend.** The keys are shared (Anlan Droi's users spend them from
  their own computers), so one computer's requests are not the keys' spend. The quota log is:
  it records what Factory reports for the key, whoever spent it.
- **Forecast on OpsLens**, from what every Anlan Droi reports. It needs a server change, and a
  Droi that is not Anlan's does not report there; the quota log already holds the sum.
- **Deadlines without a verdict.** The fewest moving parts, but with more quota than use every
  day reads the same, and nothing says whether a deadline can be met.
- **A single peak day as the upper bound.** One 54M day does not show that 37M a day holds for
  a week; the fastest stretch as long as the time left does.

## Consequences

- Routing orders keys as before: `quotaDeadlineMs` gives the same answers, on the shared
  windows. One case stays apart: a key whose week has not started and that already loses quota
  has routing's deadline at its month's end, while the ledger, which counts the week as starting
  now, lists it.
- A week that has not started is counted from now, and its row says so, with the latest start
  routing works out. Droi does not start such a week itself: the opener was removed in #358.
- The quota log moves in whole percents of a month (7.7M on a Max key) and is read only while
  this computer's Key Pool is in use, so a day's figure can be off by that much, and spend during
  a gap is counted at the next reading.
- When the keys hold far more than is spent, the verdict is *More than can be used* most of the
  time. That is the answer: fewer or smaller keys, not a warning, change it.
