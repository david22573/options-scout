# Can SPY magnitude accuracy support a small account?

**WAIT · positive EV and repeatable affordability are unproven.** Even a successful test would compare errors in two point forecasts. It would leave the sign, tails, option repricing and executable prices unknown. No eligible study observations, trade probabilities, SPY opportunity counts or net return estimates are available.

## What the contracts would need

Let X be SPY at expiration, K the center or long strike and W the distance to the short strike in dollars per share. Below are gross intrinsic values for matched, standard 100-share contracts before debits and costs. These expiration illustrations do not model the protocol's 15:45 observation or an actual liquidation.

| Structure | Gross value per share at expiration | Information missing from a magnitude MAE |
|---|---|---|
| Bull call debit spread | min(W, max(X − K, 0)) | Upside distribution relative to K. A large drop can still lose the debit. |
| Bear put debit spread | min(W, max(K − X, 0)) | Downside distribution. A large rally can still lose the debit. |
| Long ATM straddle | absolute distance of X from K | Two purchased premiums, strike versus spot offset, time decay and the tails on both sides. No short assignment while both legs remain long. |
| Long iron butterfly, bought center call and put, sold equidistant wings | min(W, absolute distance of X from K) | Capped benefit from either tail. Need all four simultaneous quotes, costs, executable depth and wing assignment handling. |
| Credit iron butterfly with reversed legs | liability equal to that capped distance | Needs sufficiently small moves for the credit, tail loss and margin analysis. Maximum matched intrinsic loss before costs is 100 times width minus total credit in dollars. |

The [OIC long iron butterfly](https://www.optionseducation.org/strategies/all-strategies/long-iron-butterfly) describes the two opposing verticals. Its [volatility overview](https://www.optionseducation.org/news/august-webinar-key-takeaways-from-straddles-to-butterflies%2C-a-volatility-toolkit) covers the straddle and short-center structure. Only call and put debit spreads are allowed in the [unchanged simulation profile](../../configs/profiles/small_account_50.yaml). The other structures are research comparisons outside that permission.

## Minimum cash and concentration

Use one package, L legs, a displayed entry debit D in dollars per share from asks paid less bids received, and a liquidation credit C from bids received less asks paid. Require depth and positive credit. The profile assumes $0.54 per leg per transaction. Base cash reserve is 100D + 2L × $0.54. Stress at one additional cent per share per leg each way adds 2L dollars. Closing P&L under this scenario is 100(C − D) less those round-trip charges and stress. For an immediate reversal the sum of leg spreads is already in D − C. Crossing the display cannot guarantee execution.

| Package | Round-trip fees | Fees plus stress | Largest cent debit at $10 base / stress | At $15 base / stress |
|---|---:|---:|---:|---:|
| Two legs | $2.16 | $6.16 | $0.07 / $0.03 | $0.12 / $0.08 |
| Four legs | $4.32 | $12.32 | $0.05 / none | $0.10 / $0.02 |

For example, the two-leg $15 stressed ceiling is floor(15 − 6.16) whole dollars of gross premium, or eight cents per share. Minimum funding for a hypothetical $0.08 package is therefore $10.16 base or $14.16 stressed with two legs, $12.32 or $20.32 with four. These are arithmetic lower bounds under the stated reserve convention. They say nothing about whether that price, permitted tick, positive exit, buying power or broker approval exists. Even if a two-leg straddle could enter under the $15 base cap, the sum of its asks would have to be at most $0.12 per share on a whole-cent grid. The midpoint signal cannot establish that condition.

| Hypothetical equity | Preferred $10 / hard $15 concentration | Two-leg $14.16 stress reserve | Four-leg $20.32 stress reserve | Two-leg / four-leg fees as % of equity |
|---|---:|---:|---:|---:|
| $50 | 20% / 30% | 28.32% | 40.64% | 4.32% / 8.64% |
| $100 | 10% / 15% | 14.16% | 20.32% | 2.16% / 4.32% |
| $250 | 4% / 6% | 5.664% | 8.128% | 0.864% / 1.728% |
| $500 | 2% / 3% | 2.832% | 4.064% | 0.432% / 0.864% |

The $20.32 example fails the fixed cap in every row. At an illustrative 10% concentration limit, minimum equity for those two stressed reserves would be $141.60 and $203.20 respectively, before broker or assignment constraints. That comparison leaves the $50 account, $10 preference, $15 per-trade/day/open limits, single position and all other gates intact.

## Evidence needed for EV

* Estimate the conditional distribution of signed changes for verticals and the distribution of capped absolute strike distances for symmetric packages. MAE rewards a conditional median. Expected cash flows depend on the whole payoff distribution. For example, moves beyond a wing increase absolute return but add no expiration value. Compare to the premium paid including the volatility risk premium and skew.
* Register a separate tradable rule, chain selection, entry latency, order type, no-fill handling, exit time and forced-close rules before a new independent test. Measure synchronized size, spreads, queue and partial-fill risk, future IV surface, dividends, rates, borrow, decay, executable exits, broker fees and missed opportunities. For each allowed decision estimate expected realized liquidation cash less entry cash, costs and contingent losses, including unsuccessful attempts. Preserve dependence and one-position constraints across overlapping signals.
* Check broker permissions, collateral and exercise cutoffs. A short American put can require payment of 100 times strike, a short call delivery of 100 shares. Dividend dates, halts, pin risk and after-hours movement can leave stock exposure even with a hedge. The long leg may require independent action. Funding, liquidation and gap losses can exceed the matched expiration payoff calculation. See [FINRA on assignment](https://syndication.finra.org/content/trading-options-understanding-assignment).

The [frozen protocol](phase4_spy_expected_move_protocol_v1.md) collects neither wing quotes nor option exits. It cannot settle these questions. No strategy change or order follows.
