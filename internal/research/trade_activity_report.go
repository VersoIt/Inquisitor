package research

import (
	"strconv"
	"strings"
	"time"

	"github.com/VersoIt/Inquisitor/internal/backtest"
	"github.com/shopspring/decimal"
)

func writeTradeActivityMarkdown(out *strings.Builder, a *backtest.TradeActivity) {
	optional := func(v *decimal.Decimal) string {
		if v == nil {
			return "undefined (no observations)"
		}
		return v.String()
	}
	out.WriteString("## Trade Activity\n\nContract: `" + a.Version + "`. Closed-trade observations, not marked-equity risk or trading approval.\n\n")
	writeMarkdownTable(out, []markdownRow{
		{"Activity period", formatReportTime(a.Start) + " to " + formatReportTime(a.End)},
		{"Net return", a.NetReturnPct.String() + "%"},
		{"Gross execution PnL", a.GrossPnL.String()},
		{"Gross vs net difference (fees only)", a.GrossVsNetDifference.String()},
		{"Average win (quote)", optional(a.AverageWinQuote)},
		{"Average loss magnitude (quote)", optional(a.AverageLossQuote)},
		{"Best trade net PnL", optional(a.BestTradeNetPnL)},
		{"Worst trade net PnL", optional(a.WorstTradeNetPnL)},
		{"Exposure time", time.Duration(a.ExposureNS).String()},
		{"Exposure", a.ExposurePct.String() + "%"},
		{"Average trade duration (ns)", optional(a.AverageTradeDurationNS)},
		{"Minimum trade duration", time.Duration(a.MinTradeDurationNS).String()},
		{"Maximum trade duration", time.Duration(a.MaxTradeDurationNS).String()},
		{"Maximum losing streak", strconv.Itoa(a.MaxLosingStreak)},
		{"Maximum realized peak-to-recovery duration", time.Duration(a.MaxRealizedDrawdownDurationNS).String()},
		{"Unrecovered realized drawdown", strconv.FormatBool(a.UnrecoveredDrawdown)},
	})
	out.WriteString("\n")
}
