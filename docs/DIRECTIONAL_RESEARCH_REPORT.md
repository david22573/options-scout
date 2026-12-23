# Options-Scout Directional Research Report (Phase C)

- Generated (UTC): `2026-12-23T07:22:33Z`
- Frozen protocol: `docs/DIRECTIONAL_RESEARCH_PROTOCOL.md` (SHA-256 `c83e17931d41991364da166a431989ab58b11b999f30c83e28d5dd5cdd90e6d9`)
- Data archive: `alpaca:/v2/stocks/bars`, `feed=sip`, `adjustment=all`, `timeframe=1Day`, fetched `2026-12-23T07:15:16Z`, requested window `2016-01-01..2026-12-23T06:55:16Z`
- Raw archive: `data/research/daily_bars.json` (gitignored local data, not committed); manifest `data/research/manifest.json`.
- Corporate actions fetched read-only: `{'cash_dividends': 550, 'cash_mergers': 3, 'forward_splits': 2, 'name_changes': 1, 'spin_offs': 2}` (vendor-adjusted bars used; no target splits observed in range; auxiliary ETFs XLK/XLY 2:1 splits 2025-12-05).

## 1. Data coverage and limitations

| Symbol | Bars | First bar | Last bar | Samples (h=3/5/10) | Sector ETF |
|---|---:|---|---|---|---|
| SPY | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | SPY |
| QQQ | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | QQQ |
| IWM | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | IWM |
| F | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | XLY |
| PFE | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | XLV |
| SOFI | 1523 | 2020-11-30 | 2026-12-22 | 1460 / 1458 / 1453 | XLF |
| NU | 1264 | 2021-12-09 | 2026-12-22 | 1201 / 1199 / 1194 | XLF |
| T | 2759 | 2016-01-04 | 2026-12-22 | 2117 / 2115 / 2110 | XLC |
| BAC | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | XLF |
| INTC | 2759 | 2016-01-04 | 2026-12-22 | 2556 / 2554 / 2549 | XLK |

Listing/coverage limitations: `SOFI` starts `2020-11-30`, `NU` starts `2021-12-09`; auxiliary sector ETF `XLC` starts `2018-06-19`, so `T` samples using XLC relative strength begin after that warm-up. The 10-name universe is a current list (survivorship bias); delisted/acquired firms are absent. Adjusted daily closes are from Alpaca SIP (`adjustment=all`). No earnings or fundamental data is used. All feature rows use data at or before date `t`; a point-in-time mutation regression test verifies future bars cannot change features.

Split: master SPY sessions; final 20% untouched holdout; development walk-forward expanding with 756-session minimum train, 252-session test windows, 252-session step, and label-overlap purge (`date_idx + h < test_start`).

| Horizon | Sessions | Samples | Development | Holdout | Holdout start | Holdout index | OOS folds |
|---:|---:|---:|---:|---:|---|---:|---:|
| 3 | 2759 | 22670 | 17180 | 5490 | 2024-10-10 | 2207 | 6 |
| 5 | 2759 | 22650 | 17180 | 5470 | 2024-10-10 | 2207 | 6 |
| 10 | 2759 | 22600 | 17180 | 5420 | 2024-10-10 | 2207 | 6 |

## 2. Pre-registered models and hypotheses

| Model | Hypothesis | Features |
|---|---|---|
| B0_unconditional | baseline | (intercept only) |
| B1_momentum_20d | baseline | ret20 |
| H1_relative_strength | yes | rs_market_5, rs_market_20, rs_sector_5, rs_sector_20 |
| H2_volatility_trend | yes | vol_trend_20, vol_trend_50 |
| H3_exhaustion_mean_reversion | yes | exhaustion_5, rsi14_norm, dist_high20 |
| H4_volume_confirmed_momentum | yes | volume_mom_20, volume_mom_5 |
| H5_regime_conditioned | yes | rs_market_20, vol_trend_20, exhaustion_5, regime, rs_market_20_x_regime, vol_trend_20_x_regime, exhaustion_5_x_regime |

Model class: L2 logistic regression (`lambda=1.0`) on training-standardized features. Conditional exceedance probabilities and return quantiles use 10 predicted-probability deciles learned only from training folds; no magnitude classifiers were fitted. Hyperparameters and decision criteria were frozen before holdout.

## 3. Primary results (OOS walk-forward and untouched holdout)

### Horizon h=3 trading sessions

| Model | OOS N | Pos rate | OOS Brier | Base Brier | Brier skill | LogLoss skill | Clustered Brier diff 95% CI | p | BH q | Holdout Brier | Holdout skill | Holdout sym+ | Holdout sym skill range |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|---:|---|
| B0_unconditional | 13171 | 0.531 | 0.24978 | 0.24978 | +0.00000 | +0.00000 | [+0.00000, +0.00000] | 1 | - | 0.24962 | +0.00000 | 0/10 | [+0.0000, +0.0000] |
| B1_momentum_20d | 13171 | 0.531 | 0.25004 | 0.24978 | -0.00106 | -0.00080 | [-0.00017, +0.00075] | 0.215 | - | 0.24961 | +0.00002 | 3/10 | [-0.0014, +0.0020] |
| H1_relative_strength | 13171 | 0.531 | 0.25055 | 0.24978 | -0.00310 | -0.00230 | [+0.00049, +0.00124] | 7.27e-06 | 1.816e-05 | 0.25001 | -0.00156 | 2/10 | [-0.0072, +0.0050] |
| H2_volatility_trend | 13171 | 0.531 | 0.24996 | 0.24978 | -0.00072 | -0.00052 | [-0.00003, +0.00041] | 0.0878 | 0.1197 | 0.24968 | -0.00026 | 4/10 | [-0.0015, +0.0014] |
| H3_exhaustion_mean_reversion | 13171 | 0.531 | 0.24986 | 0.24978 | -0.00032 | -0.00023 | [-0.00033, +0.00049] | 0.708 | 0.7077 | 0.24975 | -0.00053 | 5/10 | [-0.0030, +0.0021] |
| H4_volume_confirmed_momentum | 13171 | 0.531 | 0.24998 | 0.24978 | -0.00081 | -0.00077 | [-0.00031, +0.00068] | 0.464 | 0.4967 | 0.24931 | +0.00121 | 8/10 | [-0.0013, +0.0060] |
| H5_regime_conditioned | 13171 | 0.531 | 0.25291 | 0.24978 | -0.01254 | -0.00947 | [+0.00212, +0.00449] | 4.62e-08 | 1.731e-07 | 0.25039 | -0.00308 | 0/10 | [-0.0060, -0.0007] |

### Horizon h=5 trading sessions

| Model | OOS N | Pos rate | OOS Brier | Base Brier | Brier skill | LogLoss skill | Clustered Brier diff 95% CI | p | BH q | Holdout Brier | Holdout skill | Holdout sym+ | Holdout sym skill range |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|---:|---|
| B0_unconditional | 13171 | 0.547 | 0.24855 | 0.24855 | +0.00000 | +0.00000 | [+0.00000, +0.00000] | 1 | - | 0.24988 | +0.00000 | 0/10 | [+0.0000, +0.0000] |
| B1_momentum_20d | 13171 | 0.547 | 0.24888 | 0.24855 | -0.00132 | -0.00102 | [-0.00028, +0.00097] | 0.28 | - | 0.24995 | -0.00026 | 4/10 | [-0.0078, +0.0051] |
| H1_relative_strength | 13171 | 0.547 | 0.24946 | 0.24855 | -0.00365 | -0.00270 | [+0.00061, +0.00130] | 5.86e-08 | 1.758e-07 | 0.25002 | -0.00056 | 3/10 | [-0.0043, +0.0016] |
| H2_volatility_trend | 13171 | 0.547 | 0.24890 | 0.24855 | -0.00140 | -0.00102 | [+0.00009, +0.00066] | 0.00942 | 0.01571 | 0.24998 | -0.00041 | 2/10 | [-0.0032, +0.0036] |
| H3_exhaustion_mean_reversion | 13171 | 0.547 | 0.24876 | 0.24855 | -0.00083 | -0.00061 | [-0.00007, +0.00049] | 0.137 | 0.1708 | 0.24984 | +0.00017 | 3/10 | [-0.0033, +0.0050] |
| H4_volume_confirmed_momentum | 13171 | 0.547 | 0.24888 | 0.24855 | -0.00133 | -0.00106 | [+0.00003, +0.00067] | 0.0342 | 0.05126 | 0.24979 | +0.00036 | 4/10 | [-0.0017, +0.0049] |
| H5_regime_conditioned | 13171 | 0.547 | 0.25420 | 0.24855 | -0.02273 | -0.02023 | [+0.00406, +0.00814] | 4.82e-09 | 2.409e-08 | 0.25084 | -0.00385 | 0/10 | [-0.0068, -0.0012] |

### Horizon h=10 trading sessions

| Model | OOS N | Pos rate | OOS Brier | Base Brier | Brier skill | LogLoss skill | Clustered Brier diff 95% CI | p | BH q | Holdout Brier | Holdout skill | Holdout sym+ | Holdout sym skill range |
|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|---:|---|
| B0_unconditional | 13171 | 0.560 | 0.24815 | 0.24815 | +0.00000 | +0.00000 | [+0.00000, +0.00000] | 1 | - | 0.24968 | +0.00000 | 0/10 | [+0.0000, +0.0000] |
| B1_momentum_20d | 13171 | 0.560 | 0.24915 | 0.24815 | -0.00403 | -0.00331 | [+0.00004, +0.00200] | 0.0413 | - | 0.24996 | -0.00112 | 3/10 | [-0.0154, +0.0106] |
| H1_relative_strength | 13171 | 0.560 | 0.25003 | 0.24815 | -0.00759 | -0.00572 | [+0.00159, +0.00243] | 8.88e-21 | 1.332e-19 | 0.24975 | -0.00029 | 5/10 | [-0.0042, +0.0029] |
| H2_volatility_trend | 13171 | 0.560 | 0.24873 | 0.24815 | -0.00235 | -0.00174 | [+0.00016, +0.00103] | 0.00702 | 0.01315 | 0.25012 | -0.00178 | 2/10 | [-0.0080, +0.0038] |
| H3_exhaustion_mean_reversion | 13171 | 0.560 | 0.24943 | 0.24815 | -0.00514 | -0.00393 | [+0.00054, +0.00200] | 0.00065 | 0.001393 | 0.24962 | +0.00025 | 6/10 | [-0.0055, +0.0093] |
| H4_volume_confirmed_momentum | 13171 | 0.560 | 0.24849 | 0.24815 | -0.00135 | -0.00134 | [-0.00021, +0.00082] | 0.243 | 0.2808 | 0.24977 | -0.00035 | 3/10 | [-0.0025, +0.0014] |
| H5_regime_conditioned | 13171 | 0.560 | 0.25401 | 0.24815 | -0.02361 | -0.01862 | [+0.00457, +0.00747] | 3.47e-16 | 2.605e-15 | 0.25190 | -0.00889 | 0/10 | [-0.0144, -0.0027] |

Positive Brier diff CI means the model's Brier score is worse than the unconditional baseline. All 15 hypothesis × horizon OOS Brier skills are negative (worse than the unconditional base rate); no hypothesis produced a statistically credible OOS improvement. The best holdout Brier skills are small and inconsistent across horizons (e.g., H4 `+0.00121` at h=3, `+0.00036` at h=5, `-0.00035` at h=10; H3 `+0.00017` at h=5, `+0.00025` at h=10), and no hypothesis passes the pre-registered OOS criterion.

### Multiple-testing correction (Benjamini-Hochberg across 15 hypothesis tests)

| Horizon | Model | OOS Brier skill | Cluster CI low | p | BH q |
|---:|---|---:|---:|---:|---:|
| 10 | H1_relative_strength | -0.00759 | +0.00159 | 8.88e-21 | 1.332e-19 |
| 10 | H5_regime_conditioned | -0.02361 | +0.00457 | 3.474e-16 | 2.605e-15 |
| 5 | H5_regime_conditioned | -0.02273 | +0.00406 | 4.818e-09 | 2.409e-08 |
| 3 | H5_regime_conditioned | -0.01254 | +0.00212 | 4.617e-08 | 1.731e-07 |
| 5 | H1_relative_strength | -0.00365 | +0.00061 | 5.862e-08 | 1.758e-07 |
| 3 | H1_relative_strength | -0.00310 | +0.00049 | 7.265e-06 | 1.816e-05 |
| 10 | H3_exhaustion_mean_reversion | -0.00514 | +0.00054 | 0.00065 | 0.001393 |
| 10 | H2_volatility_trend | -0.00235 | +0.00016 | 0.007015 | 0.01315 |
| 5 | H2_volatility_trend | -0.00140 | +0.00009 | 0.009423 | 0.01571 |
| 5 | H4_volume_confirmed_momentum | -0.00133 | +0.00003 | 0.03417 | 0.05126 |
| 3 | H2_volatility_trend | -0.00072 | -0.00003 | 0.08781 | 0.1197 |
| 5 | H3_exhaustion_mean_reversion | -0.00083 | -0.00007 | 0.1367 | 0.1708 |
| 10 | H4_volume_confirmed_momentum | -0.00135 | -0.00021 | 0.2434 | 0.2808 |
| 3 | H4_volume_confirmed_momentum | -0.00081 | -0.00031 | 0.4636 | 0.4967 |
| 3 | H3_exhaustion_mean_reversion | -0.00032 | -0.00033 | 0.7077 | 0.7077 |

**Research candidates passing the frozen criterion: `[]` (none).** Decision: keep directional research in WAIT/unverified state; do not enable any qualified recommendation on directional evidence.

## 4. Exceedance probabilities and conditional return distribution

Holdout empirical exceedance probabilities by predicted-probability decile (mean predicted vs observed; full exact numbers and quantiles are in `docs/directional_research_results.json`):

### h=3 holdout exceedance

| Model | P(\|R\|>1%) pred / obs | P(\|R\|>2%) pred / obs | P(\|R\|>3%) pred / obs |
|---|---|---|---|
| B0_unconditional | 0.648 / 0.695 | 0.404 / 0.466 | 0.253 / 0.311 |
| B1_momentum_20d | 0.656 / 0.695 | 0.416 / 0.466 | 0.263 / 0.311 |
| H1_relative_strength | 0.663 / 0.695 | 0.426 / 0.466 | 0.275 / 0.311 |
| H2_volatility_trend | 0.651 / 0.695 | 0.408 / 0.466 | 0.255 / 0.311 |
| H3_exhaustion_mean_reversion | 0.658 / 0.695 | 0.421 / 0.466 | 0.269 / 0.311 |
| H4_volume_confirmed_momentum | 0.654 / 0.695 | 0.413 / 0.466 | 0.262 / 0.311 |
| H5_regime_conditioned | 0.650 / 0.695 | 0.406 / 0.466 | 0.253 / 0.311 |

Best holdout Brier model below: `H4_volume_confirmed_momentum`. Conditional realized-return quantiles (5%,25%,50%,75%,95%) by predicted-probability decile on holdout:

| Decile | N | 5% | 25% | 50% | 75% | 95% |
|---:|---:|---:|---:|---:|---:|---:|
| 0 | 743 | -0.0811 | -0.0254 | +0.0025 | +0.0251 | +0.0882 |
| 1 | 562 | -0.0595 | -0.0195 | +0.0006 | +0.0184 | +0.0653 |
| 2 | 464 | -0.0459 | -0.0150 | -0.0012 | +0.0135 | +0.0489 |
| 3 | 535 | -0.0483 | -0.0127 | +0.0012 | +0.0156 | +0.0554 |
| 4 | 545 | -0.0470 | -0.0150 | -0.0004 | +0.0143 | +0.0461 |
| 5 | 544 | -0.0462 | -0.0154 | -0.0007 | +0.0145 | +0.0452 |
| 6 | 500 | -0.0478 | -0.0168 | +0.0005 | +0.0155 | +0.0572 |
| 7 | 468 | -0.0597 | -0.0165 | +0.0026 | +0.0178 | +0.0527 |
| 8 | 504 | -0.0681 | -0.0173 | +0.0064 | +0.0230 | +0.0652 |
| 9 | 625 | -0.0705 | -0.0162 | +0.0123 | +0.0362 | +0.1010 |

### h=5 holdout exceedance

| Model | P(\|R\|>1%) pred / obs | P(\|R\|>2%) pred / obs | P(\|R\|>3%) pred / obs |
|---|---|---|---|
| B0_unconditional | 0.727 / 0.772 | 0.509 / 0.567 | 0.354 / 0.414 |
| B1_momentum_20d | 0.734 / 0.772 | 0.519 / 0.567 | 0.365 / 0.414 |
| H1_relative_strength | 0.739 / 0.772 | 0.528 / 0.567 | 0.376 / 0.414 |
| H2_volatility_trend | 0.727 / 0.772 | 0.507 / 0.567 | 0.352 / 0.414 |
| H3_exhaustion_mean_reversion | 0.736 / 0.772 | 0.523 / 0.567 | 0.370 / 0.414 |
| H4_volume_confirmed_momentum | 0.732 / 0.772 | 0.516 / 0.567 | 0.361 / 0.414 |
| H5_regime_conditioned | 0.723 / 0.772 | 0.502 / 0.567 | 0.346 / 0.414 |

Best holdout Brier model below: `H4_volume_confirmed_momentum`. Conditional realized-return quantiles (5%,25%,50%,75%,95%) by predicted-probability decile on holdout:

| Decile | N | 5% | 25% | 50% | 75% | 95% |
|---:|---:|---:|---:|---:|---:|---:|
| 0 | 682 | -0.1013 | -0.0278 | +0.0049 | +0.0341 | +0.0951 |
| 1 | 516 | -0.0961 | -0.0278 | -0.0004 | +0.0249 | +0.0871 |
| 2 | 463 | -0.0721 | -0.0225 | -0.0024 | +0.0197 | +0.0742 |
| 3 | 510 | -0.0611 | -0.0197 | -0.0022 | +0.0176 | +0.0573 |
| 4 | 522 | -0.0585 | -0.0168 | -0.0004 | +0.0203 | +0.0662 |
| 5 | 489 | -0.0504 | -0.0160 | +0.0023 | +0.0190 | +0.0560 |
| 6 | 564 | -0.0625 | -0.0203 | +0.0041 | +0.0233 | +0.0613 |
| 7 | 543 | -0.0778 | -0.0187 | +0.0078 | +0.0258 | +0.0712 |
| 8 | 519 | -0.0936 | -0.0303 | -0.0006 | +0.0262 | +0.0931 |
| 9 | 662 | -0.0953 | -0.0237 | +0.0117 | +0.0478 | +0.1467 |

### h=10 holdout exceedance

| Model | P(\|R\|>1%) pred / obs | P(\|R\|>2%) pred / obs | P(\|R\|>3%) pred / obs |
|---|---|---|---|
| B0_unconditional | 0.817 / 0.834 | 0.653 / 0.682 | 0.508 / 0.556 |
| B1_momentum_20d | 0.821 / 0.834 | 0.660 / 0.682 | 0.517 / 0.556 |
| H1_relative_strength | 0.824 / 0.834 | 0.666 / 0.682 | 0.524 / 0.556 |
| H2_volatility_trend | 0.817 / 0.834 | 0.653 / 0.682 | 0.507 / 0.556 |
| H3_exhaustion_mean_reversion | 0.819 / 0.834 | 0.657 / 0.682 | 0.512 / 0.556 |
| H4_volume_confirmed_momentum | 0.820 / 0.834 | 0.659 / 0.682 | 0.515 / 0.556 |
| H5_regime_conditioned | 0.815 / 0.834 | 0.651 / 0.682 | 0.504 / 0.556 |

Best holdout Brier model below: `H3_exhaustion_mean_reversion`. Conditional realized-return quantiles (5%,25%,50%,75%,95%) by predicted-probability decile on holdout:

| Decile | N | 5% | 25% | 50% | 75% | 95% |
|---:|---:|---:|---:|---:|---:|---:|
| 0 | 585 | -0.1250 | -0.0407 | +0.0054 | +0.0769 | +0.2046 |
| 1 | 548 | -0.1232 | -0.0430 | +0.0068 | +0.0567 | +0.1437 |
| 2 | 530 | -0.1077 | -0.0292 | +0.0104 | +0.0458 | +0.1297 |
| 3 | 608 | -0.0924 | -0.0296 | +0.0110 | +0.0444 | +0.1112 |
| 4 | 588 | -0.1213 | -0.0379 | -0.0038 | +0.0314 | +0.0910 |
| 5 | 560 | -0.1046 | -0.0268 | +0.0024 | +0.0300 | +0.0922 |
| 6 | 596 | -0.1134 | -0.0286 | -0.0034 | +0.0272 | +0.0767 |
| 7 | 493 | -0.1088 | -0.0291 | +0.0012 | +0.0278 | +0.0907 |
| 8 | 489 | -0.0660 | -0.0161 | +0.0091 | +0.0320 | +0.1154 |
| 9 | 423 | -0.0911 | -0.0153 | +0.0115 | +0.0430 | +0.1323 |

Quantile/exceedance estimates are empirical training-fold decile distributions; they are coarse conditional summaries, not fitted magnitude models. All exact per-model, per-horizon JSON entries are present in `docs/directional_research_results.json`.

## 5. Calibration, regime and symbol stability

### h=3 holdout calibration and stability

- `B0_unconditional` calibration: 0.5-0.6: n=5490, pred=0.537, obs=0.523. Regime: regime +1: skill +0.0000, regime -1: skill +0.0000.
- `B1_momentum_20d` calibration: 0.4-0.5: n=16, pred=0.489, obs=0.750, 0.5-0.6: n=5474, pred=0.536, obs=0.523. Regime: regime +1: skill -0.0004, regime -1: skill +0.0030.
- `H1_relative_strength` calibration: 0.4-0.5: n=51, pred=0.490, obs=0.510, 0.5-0.6: n=5436, pred=0.536, obs=0.524, 0.6-0.7: n=3, pred=0.603, obs=0.667. Regime: regime +1: skill -0.0015, regime -1: skill -0.0021.
- `H2_volatility_trend` calibration: 0.5-0.6: n=5490, pred=0.536, obs=0.523. Regime: regime +1: skill +0.0001, regime -1: skill -0.0029.
- `H3_exhaustion_mean_reversion` calibration: 0.4-0.5: n=101, pred=0.487, obs=0.624, 0.5-0.6: n=5389, pred=0.536, obs=0.522. Regime: regime +1: skill +0.0010, regime -1: skill -0.0116.
- `H4_volume_confirmed_momentum` calibration: 0.4-0.5: n=51, pred=0.486, obs=0.588, 0.5-0.6: n=5422, pred=0.536, obs=0.522, 0.6-0.7: n=17, pred=0.620, obs=0.765. Regime: regime +1: skill +0.0005, regime -1: skill +0.0060.
- `H5_regime_conditioned` calibration: 0.4-0.5: n=100, pred=0.486, obs=0.690, 0.5-0.6: n=5390, pred=0.537, obs=0.520. Regime: regime +1: skill -0.0002, regime -1: skill -0.0239.

### h=5 holdout calibration and stability

- `B0_unconditional` calibration: 0.5-0.6: n=5470, pred=0.550, obs=0.526. Regime: regime +1: skill +0.0000, regime -1: skill +0.0000.
- `B1_momentum_20d` calibration: 0.4-0.5: n=20, pred=0.473, obs=0.750, 0.5-0.6: n=5450, pred=0.549, obs=0.525. Regime: regime +1: skill -0.0010, regime -1: skill +0.0053.
- `H1_relative_strength` calibration: 0.5-0.6: n=5470, pred=0.549, obs=0.526. Regime: regime +1: skill -0.0004, regime -1: skill -0.0014.
- `H2_volatility_trend` calibration: 0.5-0.6: n=5470, pred=0.549, obs=0.526. Regime: regime +1: skill -0.0006, regime -1: skill +0.0010.
- `H3_exhaustion_mean_reversion` calibration: 0.4-0.5: n=22, pred=0.485, obs=0.500, 0.5-0.6: n=5448, pred=0.549, obs=0.526. Regime: regime +1: skill +0.0015, regime -1: skill -0.0098.
- `H4_volume_confirmed_momentum` calibration: 0.4-0.5: n=4, pred=0.488, obs=0.500, 0.5-0.6: n=5459, pred=0.549, obs=0.526, 0.6-0.7: n=7, pred=0.617, obs=0.857. Regime: regime +1: skill +0.0004, regime -1: skill -0.0003.
- `H5_regime_conditioned` calibration: 0.4-0.5: n=11, pred=0.492, obs=0.909, 0.5-0.6: n=5459, pred=0.550, obs=0.525. Regime: regime +1: skill -0.0019, regime -1: skill -0.0181.

### h=10 holdout calibration and stability

- `B0_unconditional` calibration: 0.5-0.6: n=5420, pred=0.566, obs=0.535. Regime: regime +1: skill +0.0000, regime -1: skill +0.0000.
- `B1_momentum_20d` calibration: 0.4-0.5: n=28, pred=0.464, obs=0.714, 0.5-0.6: n=5343, pred=0.565, obs=0.535, 0.6-0.7: n=49, pred=0.611, obs=0.449. Regime: regime +1: skill -0.0022, regime -1: skill +0.0075.
- `H1_relative_strength` calibration: 0.5-0.6: n=5420, pred=0.566, obs=0.535. Regime: regime +1: skill -0.0004, regime -1: skill +0.0007.
- `H2_volatility_trend` calibration: 0.5-0.6: n=5415, pred=0.565, obs=0.535, 0.6-0.7: n=5, pred=0.602, obs=0.600. Regime: regime +1: skill -0.0015, regime -1: skill -0.0037.
- `H3_exhaustion_mean_reversion` calibration: 0.5-0.6: n=5420, pred=0.565, obs=0.535. Regime: regime +1: skill +0.0021, regime -1: skill -0.0145.
- `H4_volume_confirmed_momentum` calibration: 0.4-0.5: n=3, pred=0.478, obs=0.333, 0.5-0.6: n=5399, pred=0.566, obs=0.535, 0.6-0.7: n=18, pred=0.618, obs=0.556. Regime: regime +1: skill +0.0000, regime -1: skill -0.0035.
- `H5_regime_conditioned` calibration: 0.4-0.5: n=97, pred=0.475, obs=0.835, 0.5-0.6: n=5316, pred=0.570, obs=0.530, 0.6-0.7: n=7, pred=0.604, obs=0.286. Regime: regime +1: skill -0.0035, regime -1: skill -0.0528.

## 6. Interpretation and limitations

- Across 22,600–22,670 samples per horizon (10 symbols, 2016-01-04 to 2026-12-22) no pre-registered directional hypothesis beat the unconditional base rate out-of-sample after date-clustered uncertainty and BH correction. Primary OOS Brier scores are ~`0.248–0.254` vs unconditional ~`0.248–0.250`; holdout sample sizes are ~5,420–5,490.
- Calibration bins show predicted probabilities compressed near the base rate (weak signal); conditional decile return medians are near zero and 5–95% ranges remain tens of basis points to ~10%+.
- Survivorship (current 10-name universe), regime dependence, absence of point-in-time earnings/fundamentals, and daily-close-only resolution limit inference. Purge prevents label overlap leakage but cannot remove dependence across adjacent dates/multiple horizons.
- **This underlying directional research does not establish, and must not be represented as, profitable options execution.** Alpaca historical option bid/ask quotes are unavailable with current credentials, and option spreads/fees/assignment risk are not modeled here. Executable recommendations remain `WAIT`; forecast metrics remain unverified/null.

## 7. Reproducible commands

```bash
cd ~/Github/options-scout
python3 scripts/fetch_directional_data.py   # read-only SIP daily bars + corporate actions -> data/research/
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout
./options-scout direction-research --archive-dir data/research --protocol docs/DIRECTIONAL_RESEARCH_PROTOCOL.md --out docs/directional_research_results.json
GOWORK=off go test -count=1 ./internal/direction
```
