# Can $50 support a liquid debit spread?

**Occasionally affordable in synthetic examples. Realistic repeatable participation and positive expected value remain unproven. WAIT.** The only $15 fit in the five-contract PFE fixture risks 28.32% of $50 and loses $5.16 on an immediate round trip at the displayed prices. One additional cent of slippage per leg on each side removes that fit.

## Method and reproducibility

Run `./options-scout feasibility` at the repository root. Its JSON contains the full six cells for each source, pair diagnostics for base PFE, marginal counts, exact failure combinations, capital sensitivities and explicit null market frequency and EV. Inspect it without saving additional repository artifacts.

```sh
./options-scout feasibility | python3 -m json.tool
GOWORK=off go test -count=1 ./internal/feasibility
```

Both sources are **synthetic and exploratory**. No historical quotes were estimated or recovered, and no validation sample was touched. Each case runs strict vertical construction and the existing cent-based risk calculation with an isolated copy of the small-account simulation profile. Each $5/$10/$15 ceiling includes costs. No risk profile, forecast, exposure ledger or live limit changes. The mechanics subtotal excludes unknown earnings only. The underlying pair evaluation keeps that rejection. Session, event, forecast and account qualification are never inferred from this subtotal.

For one 100-share vertical, entry is long ask less short bid, immediate exit is long bid less short ask. Round-trip spread friction equals the sum of the two bid/ask widths times 100. This is already in the entry-to-exit difference. The reserve is entry × 100 plus four charges of $0.50 commission and $0.04 regulatory fee, plus any stress. The $0.01 stress on four leg transactions adds $4. Maximum whole-cent entry quotes at the three caps are $0.02/$0.07/$0.12 base and none/$0.03/$0.08 stressed. A zero or negative exit credit fails even when entry is cheap. Displayed size of at least one on all four sides is necessary here and cannot establish simultaneous fills.

## One synthetic PFE snapshot

[Fixture](../../examples/replay/pfe_small_account/chains/PFE.json) at 10:30 ET on July 6, 2026. All four pairs have two-sided size, per-leg spreads within 10% of midpoint, OI ≥100 and daily volume ≥10. Entry and exit below are per share. Depth shows minimum long ask/short bid size on entry and minimum long bid/short ask size on exit.

| Long / short | DTE | Width | Entry / exit | Depth in / out | Friction / entry | All-in base | Stressed |
|---|---:|---:|---|---|---|---:|---:|
| 25.50 / 25 put | 11 | $0.50 | .16 / .12 | 30 / 25 | $4 / 25% | $18.16 | $22.16 |
| 25 / 24.50 put | 11 | $0.50 | .12 / .09 | 35 / 30 | $3 / 25% | $14.16 | $18.16 |
| 25.50 / 24.50 put | 11 | $1 | .26 / .23 | 30 / 25 | $3 / 11.54% | $28.16 | $32.16 |
| 26.50 / 27 call | 18 | $0.50 | .16 / .09 | 22 / 20 | $7 / 43.75% | $18.16 | $22.16 |

At $5 and $10 all four fail risk. At $15 three fail base risk and all four fail stressed risk. The one base fit costs 43% of gross debit to unwind immediately including fees. No scheduled exit sample is present. A dated market opportunity rate requires a denominator of complete symbol-sessions, rejected and missing observations, and de-duplicated concurrent opportunities under the one-position limit. One fixture gives none of that evidence.

## Fixed mechanical stress grid

Each cell crosses 15 calendar DTE values (7 through 21), three widths, both directions, four gross debits (4/10/20/30% of width), two per-leg bid/ask widths (1/3 cents) and four book states. Long strike is 25, short strike one width higher for calls or lower for puts. Short bid is 20 cents, long ask is short bid plus debit. Offset each other side by its specified quote width. Sizes start at one, volume at 10 and OI at 100. Independently switch short volume/OI to 9/99 and long ask size to zero. The 1-cent and 3-cent cases incur $2 and $6 combined friction respectively before fees. These are isolated arithmetic stress cases. They imply no option surface, actual listing, estimate of time decay or likelihood.

| Extra cents per leg each way | Cap | All-in within cap / 2,880 | Mechanical / 2,880 | Mechanical at widths .50 / 1 / 2 |
|---:|---:|---:|---:|---|
| 0 | $5 | 240 | 0 | 0 / 0 / 0 |
| 0 | $10 | 720 | 60 | 30 / 30 / 0 |
| 0 | $15 | 1,440 | 150 | 60 / 60 / 30 |
| 1 | $5 | 0 | 0 | 0 / 0 / 0 |
| 1 | $10 | 240 | 0 | 0 / 0 / 0 |
| 1 | $15 | 960 | 90 | 30 / 30 / 30 |

Calls and puts split every count equally by design. At base $15 there are 10 mechanical cases per DTE. A $2 gross debit cannot produce a positive immediate credit with even $2 friction. Equal grid weights are **not market frequencies**.

At base $15, risk, low liquidity, missing size and wide quotes each reject 1,440 cases. Nonpositive close credit rejects 480. Counting mutually exclusive sets yields 180 risk-only, 150 liquidity-only, 150 size-only, 90 wide-only and 30 exit-only. Another 2,130 fail multiple checks, including 180 failing exactly risk, liquidity, size and width. The remaining 150 meet the mechanical checks. Unknown event coverage affects all 2,880. Generic risk and the detailed gross/all-in reason describe the same failure.

## Hypothetical concentration

Only the denominator changes. Cap percentages and fees assume one position. The last columns count mechanical cases at $15 that also use at most 10% of hypothetical capital, a descriptive sensitivity chosen for comparison. This adds no trading rule.

| Capital | $5 / $10 / $15 as % | $2.16 fees as % | $14.16 PFE risk as % | Grid base / stress within 10% | PFE base / stress within 10% |
|---:|---|---:|---:|---|---|
| $50 | 10 / 20 / 30 | 4.32 | 28.32 | 0 / 0 | 0 / 0 |
| $100 | 5 / 10 / 15 | 2.16 | 14.16 | 60 / 0 | 0 / 0 |
| $250 | 2 / 4 / 6 | 0.864 | 5.664 | 150 / 90 | 1 / 0 |
| $500 | 1 / 2 / 3 | 0.432 | 2.832 | 150 / 90 | 1 / 0 |

More capital reduces concentration at fixed caps. It does nothing to improve quote quality, edge or dollar friction. Short-leg assignment, gaps, unavailable exits, broker permissions and potential cash needs are additional constraints. The configured $50, $10 preference, $15 per-trade/day/open limits and single-position rule stand.
