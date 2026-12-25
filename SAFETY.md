# Safety Rules

This project is a research and recommendation assistant.

## It MUST NOT:
- Place live trades automatically
- Automate Robinhood or any broker UI
- Use unofficial broker APIs
- Bypass broker protections
- Store broker credentials in committed files
- Recommend undefined-risk options (naked calls/puts, naked short shares)
- Recommend trades without a max-loss calculation

## It MUST:
- Default to WAIT unless the setup is clean
- Calculate and display max risk on every recommendation
- Include entry trigger and invalidation on every recommendation
- Respect configured per-trade and per-day risk limits
- Log every recommendation to the journal for later review

## All execution is manual.

No order placement logic shall be added to this codebase.

## Recommendation exposure

`auto-recommend`, `auto-watchlist` and `recommend-packet` accept `--account-state` and `--ledger`. A directional paper result requires dated state, known round-trip costs and remaining day, portfolio, position and direction capacity. Watchlist results are independent alternatives. Journal entries never reserve risk. Legacy `recommend` has only midpoint risk and returns diagnostics with WAIT.

An explicit file path must resolve and parse. Replay discovers optional files in its directory and propagates read and parse failures. A broker snapshot without confirmed events leaves exposure unknown. Only an explicit paper starting state establishes an empty baseline. The exposure summary records the input source and whether replay completed. Completeness describes the supplied ledger, which the caller must reconcile with the broker.

Use chronological JSONL with unique event IDs, one position ID per lifecycle, timestamps, symbol and CALL or PUT. Keep identity fields and any leg IDs consistent. A positive-risk FILL may follow PENDING_OPEN or stand alone. PENDING_CANCEL releases only a pending reservation. CLOSE ends only a fill. Record fees with the opening risk. Closing and cancellation rows carry zero amounts. Repeated fills and ambiguous transitions block exposure until reconciled.

Current packet decisions require a provider-confirmed open market, recorded session evidence, complete chains, dated liquidity and fresh sized quotes. Old packets without this evidence stay WAIT. Use `recommend-packet --as-of <RFC3339>` for offline diagnostics only. This mode always returns WAIT and skips journaling. Packet timestamps require explicit timezone offsets.
