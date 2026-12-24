# Options-specific research assessment

**Rank 1 is the sole proposed next study.** This is a design comparison. No family was evaluated on a holdout or selected by searching parameters. The directional [rejection ledger](rejection_ledger.json) stays closed. A risk-neutral price can embed insurance demand, supply constraints and risk premia. Even an accurate forecast of movement magnitude leaves direction, entry price, exit liquidity and net payoff unresolved.

## Ranking

Overall order favors an interpretable economic question that can be falsified with few new inputs. Credibility assesses the mechanism, access assesses current data plus the difficulty of closing gaps, and effort estimates one engineer's prototype days after data access. Costs below are incremental planning ranges based on the [provider comparison](options_provider_comparison.md), before storage, licenses, underlying feeds or time to collect independent observations. Dollar figures are planning scenarios, with no purchase authority. The $199 scenario uses one month of Massive Advanced within its personal storage license, subject to sample verification. A smaller Databento batch might fit within eligible credits, with analytics and additional inputs costed separately. ThetaData sticker prices are excluded because of archival restrictions. No family has verified executable option history today.

| Rank | Family | Economic credibility | Data access | Effort | Cost for an initial data slice |
|---:|---|---|---|---:|---|
| 1 | Expected move vs conditional realized move | High for magnitude | Best relative, missing synchronized quotes | 3–5 days | $0 schema pilot, $199 history scenario |
| 2 | Implied vs realized variance | High for risk pricing | Moderate, missing validated IV | 5–8 days | $199 with IV |
| 3 | Term structure | Moderate–high | Moderate, two maturities | 6–10 days | $199 with IV |
| 4 | Put/call skew | Moderate–high | Lower, tail and delta coverage | 7–12 days | $199 with Greeks |
| 5 | Event volatility repricing | High for event risk | Low, timestamped event history absent | 10–15 days | $199 plus event archive quote |
| 6 | Post-earnings drift | Moderate, equity effect may be priced | Very low, surprise vintages absent | 12–20 days | $199 plus consensus and release licenses, price unknown |
| 7 | Adjacent relative value | Low after costs | Low, sequencing and fills | 15–25 days | $199 quote scenario, complex-book data extra and unpriced |

All structures below are research mappings only. Current scope permits only standard 100-share call or put debit verticals within the existing caps. A two-sided volatility position or multi-expiry book would exceed the current strategy or single-position constraints. No short-volatility, calendar or multi-position approval is implied.

## 1. Expected move vs historical conditional moves

* **Rationale.** A near-the-money call and put price the two tails together. Their sum divided by spot is a magnitude proxy with an insurance premium, without a directional prediction. [Cboe illustrates event move pricing](https://www.cboe.com/insights/posts/what-options-data-may-indicate-about-mag-7-earnings).
* **Data and gap.** Need same-strike, same-expiry synchronized two-sided quotes, contemporaneous spot, exchange sessions, adjustments, and a subsequent matched price return. Existing SIP daily history supports engineering the lagged benchmark. Indicative snapshots support parser tests only. Missing verified paired quotes, precise spot alignment and an independent evaluation window.
* **Falsifiable test.** For SPY at a single fixed time with 14 calendar days to a listed expiry, does the normalized ATM straddle midpoint reduce mean absolute error for absolute spot return to expiry versus the trailing median of completed, horizon-matched moves in the same lagged volatility regime? Reject unless the date-block confidence interval for the loss difference lies below zero. Midpoints here measure the signal only.
* **Leakage and cost.** Freeze quote age, ATM ties, missing days, regime cutoff, training window, return clock and overlap handling before seeing labels. No future strike selection or revised dividends. No trade capital needed to score. A single debit vertical is directional and cannot replicate this signal. A later mapping would face high friction under $15 and require its own evidence.

## 2. Implied vs subsequently realized volatility

* **Rationale.** Insurance pricing may make implied variance systematically different from future physical variance. See [Federal Reserve research on variance risk premia](https://www.federalreserve.gov/Pubs/feds/2007/200711/200711pap.pdf).
* **Data and gap.** Need dated ATM IV with model conventions, rates, dividends, quotes and matching intraday/overnight returns. SIP bars exist, as do current indicative Greeks. A verified historical IV panel, early-exercise treatment and variance clock are missing.
* **Test.** Does 14-day ATM implied variance beat a trailing 20-session realized-variance forecast on matched forward variance using mean squared error? Reject without an independent loss reduction. Avoid full-sample volatility scaling, retroactive IV revisions and overlapping labels crossing folds.
* **Capital and friction.** Forecast scoring is affordable. One narrow debit vertical has residual delta and limited vega. A variance exposure is poorly matched to $50 and repeated hedging costs are severe.

## 3. Volatility term structure and relative pricing

* **Rationale.** Short-lived uncertainty may load differently on nearby maturities. Compare total variance over elapsed time before inferring forward variance.
* **Data and gap.** Need simultaneous 7- and 21-day surfaces, underlying, carry, session and event calendars. Current snapshots can represent several expiries. Historical synchronized maturities, calendar-arbitrage checks and point-in-time event flags are absent.
* **Test.** Does the implied variance increment between days 7 and 21 improve the realized variance forecast for that interval versus flat 21-day IV? Reject if out-of-sample squared loss does not fall. Avoid interpolation through unseen listings, asynchronous legs and using subsequent event dates.
* **Capital and friction.** Compare same-expiry debit verticals at different maturities as mutually exclusive research alternatives. A direct term position would need multiple expirations and assignment controls outside this profile. High cost sensitivity, poor $50 fit.

## 4. Put/call skew and asymmetric distributions

* **Rationale.** Downside protection demand can separate put and call IV. [Cboe's skew discussion](https://www.cboe.com/insights/posts/dawn-of-a-new-era-brings-on-the-existence-of-skew/) motivates checking whether asymmetry adds predictive information.
* **Data and gap.** Need matched absolute-delta call/put IV, ATM IV, synchronized spot and historical downside returns. Daily returns and indicative deltas exist. Missing reliable wing quotes, a consistent delta definition and enough independent tail events.
* **Test.** Does a 14-day 25-delta put-minus-call IV difference improve downside semivariance squared loss over ATM IV alone? Reject absent incremental improvement. Avoid ex-post delta choice, dropping missing wings selectively and learning tail thresholds on the test sample.
* **Capital and friction.** A single put debit vertical caps downside exposure cost but embeds the skew being tested. Cheap wings may have poor depth. Very high spread sensitivity and weak $50 fit.

## 5. Event-driven volatility repricing

* **Rationale.** Once a scheduled announcement resolves uncertainty, its component of option value may disappear. [Event-risk evidence](https://academic.oup.com/rof/article/29/4/963/8079062) motivates separating repricing from the price jump.
* **Data and gap.** Need release timestamps and revisions as known beforehand, matched non-event dates, pre/post quotes, IV, spot and halts. The earnings adapter can represent unavailable coverage. No verified historical release vintages or event quote panel exist.
* **Test.** Is the pre-to-post decline in fixed-expiry ATM total variance larger than on preselected matched non-event windows after accounting for elapsed time? Reject if the paired effect does not exceed zero. Prevent leakage from rescheduled announcements, retrospective exclusion of halts and post-jump strike selection.
* **Capital and friction.** No direct single-vertical volatility isolation. A post-event debit vertical would require independent direction and clear event coverage. Gap risk, wide opening quotes and current event gates make the $50 fit poor.

## 6. Post-earnings drift with point-in-time data

* **Rationale.** Delayed response to an unexpected release could persist after publication. A premium paid after the announcement could absorb the entire effect.
* **Data and gap.** Need timestamped original EPS, pre-release consensus vintages, first eligible quote after dissemination, adjustments, fresh event coverage and scheduled exits. Only underlying bars and event-provider plumbing exist. Missing a revision-safe surprise database and executable option history.
* **Test.** Does a single predeclared surprise-sign debit vertical after release earn positive mean net P&L and beat matched non-event verticals at the fixed exit? Failure of either condition rejects. Block by issuer/date and exclude revised forecasts, backdated timestamps and same-bar entries before release.
* **Capital and friction.** One call or put debit spread is mechanically compatible if all gates pass. Limited event counts, single-position conflicts and post-release spreads make $50 participation uncertain and cost sensitivity high.

## 7. Relative value between adjacent strikes or expirations

* **Rationale.** Local pricing irregularities may disappear once simultaneous quotes replace stale marks. [Options Industry Council spread mechanics](https://www.optionseducation.org/referencelibrary/faq/strategies) highlight crossing costs.
* **Data and gap.** Need sequenced NBBO updates, conditions, size changes, complex-book evidence, fees, adjusted deliverables, neighboring listings and exits. The scanner enumerates verticals and computes conservative friction. No synchronized tick archive, queue model or spread-fill evidence exists.
* **Test.** For a fixed adjacent-strike comparison, does the initially cheaper width-normalized same-expiry vertical outperform its predeclared neighbor after crossing both ways and stress costs, with positive standalone net returns? Reject if either fails. Never pair future ticks, assume stale quotes survive, or select only surviving strikes.
* **Capital and friction.** One narrow debit vertical may fit. Holding both sides of a relative-value comparison or crossing expirations is outside scope. Tick-level apparent advantages are especially vulnerable to costs.

## Evidence boundary

These questions are sketches, not frozen protocols. Before any validation, freeze population, exclusions, clocks, baseline, effect threshold, loss, dependence correction, sample size and stopping rule. Reserve genuinely independent data after the freeze. No Phase C holdout reuse, unrestricted search, hypothetical fills or inference of positive trade EV from forecast skill.
