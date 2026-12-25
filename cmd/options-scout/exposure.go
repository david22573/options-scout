package main

import (
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/packet"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
	"github.com/spf13/cobra"
)

type exposurePaths struct{ account, ledger string }

func (p *exposurePaths) flags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&p.account, "account-state", "", "Dated account snapshot or explicit paper starting state")
	cmd.Flags().StringVar(&p.ledger, "ledger", "", "Confirmed exposure ledger (JSONL)")
}

func blockedRecommendation(r packet.RecommendationResult, code string) packet.RecommendationResult {
	return packet.RecommendationResult{
		Symbol: r.Symbol, Timestamp: r.Timestamp, PacketPath: r.PacketPath, PacketSHA256: r.PacketSHA256,
		DTEMin: r.DTEMin, DTEMax: r.DTEMax, Validation: r.Validation,
		Decision: strategies.DecisionWait, Grade: "WAIT", WaitReason: code,
		ReasonCodes: mergeReasonCodes(r.ReasonCodes, []string{code}),
	}
}

func (p exposurePaths) enforce(r packet.RecommendationResult, cfg *config.Config, at time.Time) packet.RecommendationResult {
	if r.Decision == strategies.DecisionWait {
		return r
	}
	if p.account == "" {
		return blockedRecommendation(r, "ACCOUNT_STATE_MISSING")
	}
	state, err := risk.LoadAccountState(p.account)
	if err != nil {
		return blockedRecommendation(r, "ACCOUNT_STATE_UNREADABLE")
	}
	var events []risk.ExposureEvent
	if p.ledger != "" {
		events, err = risk.LoadExposureEvents(p.ledger)
		if err != nil {
			return blockedRecommendation(r, "EXPOSURE_LEDGER_UNREADABLE")
		}
	}
	snap := risk.ComputeExposure(state, events, at)
	if !snap.StateValid {
		return blockedRecommendation(r, snap.ReasonCode)
	}
	if r.FeeBreakdown == nil || !r.FeeBreakdown.Known {
		return blockedRecommendation(r, "UNKNOWN_COSTS")
	}
	cents, err := risk.MoneyCentsPositive(r.AllInMaxRisk, "all_in_risk")
	if err != nil || r.AllInMaxRisk < r.MaxRisk {
		return blockedRecommendation(r, "INVALID_ALL_IN_RISK")
	}
	var dir string
	switch r.Decision {
	case strategies.DecisionCallDebitSpread:
		dir = "CALL"
	case strategies.DecisionPutDebitSpread:
		dir = "PUT"
	default:
		return blockedRecommendation(r, "UNSUPPORTED_EXPOSURE_DIRECTION")
	}
	if err := risk.BuildDailyLimitCheck(snap, cfg.Account).CheckCents(cents, dir); err != nil {
		return blockedRecommendation(r, strings.SplitN(err.Error(), ":", 2)[0])
	}
	return r
}

// The legacy midpoint selector cannot substantiate all-in risk.
func legacyDiagnostic(r strategies.Recommendation) strategies.Recommendation {
	if r.Decision == strategies.DecisionWait {
		return r
	}
	return strategies.Recommendation{Symbol: r.Symbol, Decision: strategies.DecisionWait, WaitReason: "ALL_IN_EXPOSURE_UNVERIFIED", ScoreTotal: r.ScoreTotal, ScoreDetail: r.ScoreDetail}
}
