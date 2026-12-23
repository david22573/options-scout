package packet

import (
	"fmt"
	"strings"
)

func RenderValidation(v ValidationResult) string {
	var sb strings.Builder
	sb.WriteString("# Packet Validation\n\n")
	sb.WriteString(fmt.Sprintf("- Valid: `%t`\n", v.Valid))
	sb.WriteString(fmt.Sprintf("- Template mode: `%t`\n", v.TemplateMode))
	sb.WriteString(fmt.Sprintf("- Candidate count: `%d`\n", v.CandidateCount))
	if len(v.MissingFields) > 0 {
		sb.WriteString("- Missing fields:\n")
		for _, f := range v.MissingFields {
			sb.WriteString(fmt.Sprintf("  - `%s`\n", f))
		}
	}
	if len(v.Errors) > 0 {
		sb.WriteString("- Errors:\n")
		for _, e := range v.Errors {
			sb.WriteString(fmt.Sprintf("  - %s\n", e))
		}
	}
	if len(v.Warnings) > 0 {
		sb.WriteString("- Warnings:\n")
		for _, w := range v.Warnings {
			sb.WriteString(fmt.Sprintf("  - %s\n", w))
		}
	}
	return sb.String()
}

func RenderRecommendation(r RecommendationResult) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# Packet Recommendation — %s\n\n", r.Symbol))
	sb.WriteString(fmt.Sprintf("- Decision: `%s`\n", r.Decision))
	sb.WriteString(fmt.Sprintf("- Grade: `%s`\n", r.Grade))
	sb.WriteString(fmt.Sprintf("- Score: `%d`\n", r.Score))
	if r.Decision == "WAIT" && strings.TrimSpace(r.WaitReason) != "" {
		sb.WriteString(fmt.Sprintf("- Wait reason: `%s`\n", r.WaitReason))
	}
	if len(r.MissingFields) > 0 {
		sb.WriteString("- Missing fields:\n")
		for _, f := range r.MissingFields {
			sb.WriteString(fmt.Sprintf("  - `%s`\n", f))
		}
	}
	if r.Decision != "WAIT" {
		sb.WriteString(fmt.Sprintf("- Setup: `%s`\n", r.Setup))
		sb.WriteString(fmt.Sprintf("- Entry trigger: `%s`\n", r.EntryTrigger))
		sb.WriteString(fmt.Sprintf("- Invalidation: `%s`\n", r.Invalidation))
		sb.WriteString(fmt.Sprintf("- Spread: `%s`\n", r.Spread))
		if r.LongContractID != "" || r.ShortContractID != "" {
			sb.WriteString(fmt.Sprintf("- Contract IDs: Long `%s` | Short `%s`\n", r.LongContractID, r.ShortContractID))
		}
		sb.WriteString(fmt.Sprintf("- Expiration: `%s`\n", r.Expiration))
		if r.DTEMax > 0 {
			sb.WriteString(fmt.Sprintf("- DTE bounds: `%d-%d`\n", r.DTEMin, r.DTEMax))
		}
		sb.WriteString(fmt.Sprintf("- Debit/Credit: `%s`\n", r.DebitOrCredit))
		if r.ConservativeDebit > 0 {
			sb.WriteString(fmt.Sprintf("- Conservative debit: `$%.2f` | Midpoint (info only): `$%.3f` | Exit credit: `$%.2f`\n",
				r.ConservativeDebit, r.MidpointDebit, r.ExitCredit))
		}
		if r.CombinedSpreadFrictionUSD > 0 {
			sb.WriteString(fmt.Sprintf("- Combined spread friction: `$%.2f` (%.2f%%)\n",
				r.CombinedSpreadFrictionUSD, r.CombinedSpreadFrictionPct*100))
		}
		sb.WriteString(fmt.Sprintf("- Max risk: `$%.2f`\n", r.MaxRisk))
		if r.AllInMaxRisk > 0 || (r.FeeBreakdown != nil && r.FeeBreakdown.Known) {
			totalCosts := 0.0
			if r.FeeBreakdown != nil {
				totalCosts = r.FeeBreakdown.TotalCostsUSD
			}
			sb.WriteString(fmt.Sprintf("- All-in max risk: `$%.2f` | Total costs: `$%.2f`\n", r.AllInMaxRisk, totalCosts))
		}
		sb.WriteString(fmt.Sprintf("- Max profit: `$%.2f`\n", r.MaxProfit))
		sb.WriteString(fmt.Sprintf("- Breakeven: `%.2f`\n", r.Breakeven))
		sb.WriteString(fmt.Sprintf("- Take profit plan: %s\n", r.TakeProfitPlan))
		sb.WriteString(fmt.Sprintf("- Stop condition: %s\n", r.StopCondition))
	}
	if len(r.ReasonCodes) > 0 {
		sb.WriteString("- Reason codes: ")
		for i, code := range r.ReasonCodes {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString("`" + code + "`")
		}
		sb.WriteString("\n")
	}
	return sb.String()
}
