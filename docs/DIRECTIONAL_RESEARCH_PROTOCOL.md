# Options-Scout Directional Research Protocol (Pre-Registered)

Status: frozen before evaluating the untouched holdout.
Scope: Phase C underlying directional research for Options-Scout.

## 1. Data

- Source: Alpaca Market Data `GET /v2/stocks/bars`, `timeframe=1Day`, `feed=sip`, `adjustment=all`, `sort=asc`.
- Fetch window: `2016-01-01` through `now - 20 minutes` (UTC); observed first bar `2016-01-04`, last bar `2026-12-22`.
- Target universe (10): `SPY, QQQ, IWM, F, PFE, SOFI, NU, T, BAC, INTC`.
- Auxiliary sector/market ETFs used only as feature inputs: `XLY, XLV, XLF, XLC, XLK` (plus SPY as market).
- Sector map: SPY→SPY, QQQ→QQQ, IWM→IWM, F→XLY, PFE→XLV, SOFI→XLF, NU→XLF, T→XLC, BAC→XLF, INTC→XLK.
- Raw bar archive is stored locally under gitignored `data/research/` (not committed). `scripts/fetch_directional_data.py` reproduces it read-only and writes a manifest.
- Prices are split/dividend adjusted (`adjustment=all`); corporate actions are documented in the manifest/report. `XLC` starts `2018-06-19`; `SOFI` starts `2020-11-30`; `NU` starts `2021-12-09`; all other symbols start `2016-01-04`.
- Survivorship limitation: the universe is a current list of 10 liquid names; delisted/acquired firms are absent. Results are conditional on this universe and are not a survivorship-free cross-section.
- No fundamental/earnings forecast data is used in Phase C features.

## 2. Labels and Horizons

- Horizons: `h = 3, 5, 10` trading sessions.
- Entry price: close at session `t`. Label: `R_h(t) = Close(t+h) / Close(t) - 1` using the same symbol's SIP daily bars.
- Positive label: `Y_pos = 1[R_h > 0]`; negative probability is reported as the complement of positive probability (ties are treated as non-positive; exact zero returns are negligible in daily adjusted bars).
- Magnitude labels (descriptive probabilities, not separate fitted classifiers): exceedance events `|R_h| > 0.01`, `|R_h| > 0.02`, `|R_h| > 0.03` (1%, 2%, 3%).

## 3. Point-in-Time Features

All features for a sample dated `t` use only bars with dates `<= t`. Market/sector features use the same calendar date `t` in the corresponding ETF series. A target sample requires at least 60 prior bars and a valid SPY history with at least 200 prior bars; this warm-up determines the first usable sample.

Definitions (daily log/returns computed from adjusted closes unless noted; `vol20` = sample standard deviation of daily simple returns over the last 20 sessions, floored at 1e-4):
- `ret1`, `ret5`, `ret20` = `Close(t)/Close(t-k) - 1`.
- `sma20`, `sma50` = simple averages of close over 20/50 sessions; `max20` = highest close over 20 sessions.
- `rsi14` = 14-session average gain / (average gain + average loss) × 100 (simple average; 50 if both zero).
- `volRatio` = average daily volume over last 5 sessions / average daily volume over last 20 sessions.
- `spyRet5`, `spyRet20`, `spySma200` from SPY; `secRet5`, `secRet20` from the mapped sector ETF.
- `regime = +1` if `SPY.Close(t) > SPY.SMA200(t)` else `-1`.

Feature vector (ordered):
1. `rs_market_5 = ret5 - spyRet5`
2. `rs_market_20 = ret20 - spyRet20`
3. `rs_sector_5 = ret5 - secRet5`
4. `rs_sector_20 = ret20 - secRet20`
5. `vol_trend_20 = log(Close/sma20) / vol20`
6. `vol_trend_50 = log(Close/sma50) / vol20`
7. `exhaustion_5 = -(ret5 / max(vol20*sqrt(5), 1e-4))`
8. `rsi14_norm = (rsi14 - 50) / 50`
9. `dist_high20 = Close/max20 - 1`
10. `volume_mom_20 = ret20 * (volRatio - 1)`
11. `volume_mom_5 = ret5 * (volRatio - 1)`
12. `regime` (+1/-1)
13. `rs_market_20_x_regime = rs_market_20 * regime`
14. `vol_trend_20_x_regime = vol_trend_20 * regime`
15. `exhaustion_5_x_regime = exhaustion_5 * regime`
16. `ret20` (kept for the simple momentum baseline)

## 4. Pre-Registered Hypotheses and Baselines

Every model uses the same binary label `Y_pos` for horizon `h` and is fitted only on training folds before purging.

- `H1_relative_strength`: features 1-4 (`rs_market_5, rs_market_20, rs_sector_5, rs_sector_20`).
- `H2_volatility_trend`: features 5-6 (`vol_trend_20, vol_trend_50`).
- `H3_exhaustion_mean_reversion`: features 7-9 (`exhaustion_5, rsi14_norm, dist_high20`).
- `H4_volume_confirmed_momentum`: features 10-11 (`volume_mom_20, volume_mom_5`).
- `H5_regime_conditioned`: features 2,5,7,12,13,14,15 (`rs_market_20, vol_trend_20, exhaustion_5, regime` plus their regime interactions and `exhaustion_5_x_regime`).
- `B0_unconditional`: intercept-only model (training positive base rate).
- `B1_momentum_20d`: single feature `ret20` logistic baseline.

Model class: L2-regularized logistic regression (`lambda = 1.0`) on features standardized with training-fold mean and population standard deviation (std 0 → 1); intercept unregularized. Newton/IRLS fit, max 30 iterations, convergence tolerance 1e-7, probability clipping 1e-6. No hyperparameter tuning and no threshold optimization.

## 5. Walk-Forward Validation

- Master calendar: SPY sessions ordered chronologically. The final 20% of sessions (rounded down index `floor(0.8 * N)`) are the untouched holdout. No model, feature, or threshold decision may use holdout labels until the single final evaluation.
- Development period: all sessions strictly before the holdout start date.
- Expanding chronological walk-forward on the development period:
  - minimum training window: 756 trading sessions;
  - test window: 252 trading sessions;
  - step: 252 trading sessions;
  - first test window starts at calendar index 756; subsequent windows start +252 sessions;
  - a training sample at date index `i` is purged if `i + h >= test_start_index` (overlapping forward label windows cannot enter training).
- Holdout evaluation: fit on all development samples with `date_index + h < holdout_start_index`, evaluate once on all holdout samples.
- Predictions from all walk-forward test windows are pooled as out-of-sample (OOS) walk-forward results. Holdout results are reported separately.

## 6. Metrics and Decision Rules

Primary label metrics on OOS walk-forward and holdout:
- Brier score, log loss, accuracy at 0.5, positive base rate.
- Skill score vs unconditional baseline: `1 - model/baseline` for Brier and log loss.
- Calibration: 10 equal-width probability buckets (counts, mean predicted probability, observed positive rate).
- Date-clustered uncertainty: per-trade-date mean Brier difference (model minus unconditional baseline), standard error across trade dates, 95% normal CI, two-sided p-value. Log-loss differences are reported descriptively.
- Multiple-testing correction: Benjamini-Hochberg q-values across all 15 hypothesis×horizon primary tests using the OOS walk-forward date-clustered p-values. Baselines are not included in the BH family.
- Conditional return distribution: for each model and horizon, 10 training-set predicted-probability deciles (quantile boundaries from training predictions). Test samples are assigned to the matching decile; the empirical training-fold return distribution supplies conditional quintiles (5%, 25%, 50%, 75%, 95%) and empirical exceedance probabilities for `|R| > 1%, 2%, 3%`. Report mean predicted exceedance and realized exceedance on OOS/holdout.
- Regime stability: OOS/holdout Brier and skill aggregated by `regime = +1` vs `-1`.
- Symbol stability: OOS/holdout Brier and skill per symbol; report min/max and count of symbols with positive Brier skill.

Pre-registered research-success criterion (no threshold search): a hypothesis at a horizon is a *research candidate* only if its OOS walk-forward Brier skill vs `B0_unconditional` is positive, its date-clustered 95% CI for Brier difference excludes 0 (model better), its BH q-value is `< 0.05`, and the untouched holdout Brier skill is positive. Passing this criterion remains unverified for options execution and does not establish profitable trading; no live recommendations are enabled by Phase C.

## 7. Limitations

- Research is on underlying daily closes, not historical option bid/ask quotes; directional skill cannot be converted into option P&L without historical option quotes, spreads, fees and slippage.
- No point-in-time earnings/surprise data; event risk is unmodeled.
- Corporate-action adjustment uses vendor-adjusted closes; dividend tax/total-return nuances are not modeled.
- Current-universe survivorship, regime-specific sample sizes, overlapping labels (mitigated by purge, not eliminated), and multiple-horizon dependence remain limitations.
- Any later news/LLM annotations must be timestamped/sourced and cannot override hard gates or this frozen protocol.
