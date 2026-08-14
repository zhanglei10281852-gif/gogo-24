package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"cbamcalc/internal/config"
	"cbamcalc/internal/engine"
)

type Format string

const (
	FormatText Format = "text"
	FormatJSON Format = "json"
)

func Render(w io.Writer, result *engine.CalculationResult, cfg *config.Config, format Format) error {
	switch format {
	case FormatJSON:
		return renderJSON(w, result, cfg)
	default:
		return renderText(w, result, cfg)
	}
}

type jsonOutput struct {
	Totals     engine.GroupSummary      `json:"totals"`
	ByQuarter  []engine.GroupSummary    `json:"summary_by_quarter"`
	ByCategory []engine.GroupSummary    `json:"summary_by_category"`
	BySupplier []engine.GroupSummary    `json:"summary_by_supplier"`
	Batches    []jsonBatchDetail        `json:"batch_details"`
	Warnings   []string                 `json:"warnings,omitempty"`
	Errors     []string                 `json:"errors,omitempty"`
	Metadata   map[string]interface{}   `json:"metadata"`
}

type jsonBatchDetail struct {
	BatchID               string  `json:"batch_id"`
	HSCode                string  `json:"hs_code"`
	Status                string  `json:"status"`
	Category              string  `json:"category,omitempty"`
	WeightTonnes          float64 `json:"weight_tonnes"`
	OriginCountry         string  `json:"origin_country"`
	Importer              string  `json:"importer"`
	Supplier              string  `json:"supplier,omitempty"`
	DeclarationDate       string  `json:"declaration_date"`
	Quarter               string  `json:"quarter,omitempty"`
	TotalEmbeddedEmission float64 `json:"total_embedded_emission_tco2e"`
	EmissionSource        string  `json:"emission_source"`
	UsedDefaultFactor     bool    `json:"used_default_factor"`
	PayableEmission       float64 `json:"payable_emission_tco2e"`
	CostEUR               float64 `json:"cost_eur"`
	IsExempt              bool    `json:"is_exempt"`
	IsExcluded            bool    `json:"is_excluded"`
	HasError              bool    `json:"has_error"`
	Note                  string  `json:"note,omitempty"`
}

func renderJSON(w io.Writer, result *engine.CalculationResult, cfg *config.Config) error {
	out := jsonOutput{
		Totals:     result.Totals,
		ByQuarter:  result.ByQuarter,
		ByCategory: result.ByCategory,
		BySupplier: result.BySupplier,
		Warnings:   result.Warnings,
		Errors:     result.Errors,
		Metadata: map[string]interface{}{
			"free_allocation_rate":  cfg.FreeAllocationRate,
			"exemption_threshold_t": cfg.ExemptionThreshold,
			"carbon_prices":         cfg.CarbonPrices,
		},
	}

	for _, b := range result.Batches {
		detail := jsonBatchDetail{
			BatchID:               b.BatchID,
			HSCode:                b.HSCode,
			Status:                string(b.Status),
			WeightTonnes:          b.WeightTonnes,
			OriginCountry:         b.OriginCountry,
			Importer:              b.Importer,
			Supplier:              b.Supplier,
			DeclarationDate:       b.DeclarationDate,
			TotalEmbeddedEmission: b.TotalEmbeddedEmission,
			EmissionSource:        b.EmissionSource,
			UsedDefaultFactor:     b.EmissionSource == "default_factor",
			PayableEmission:       b.PayableEmission,
			CostEUR:               b.CostEUR,
			IsExempt:              b.Status == engine.StatusExempt,
			IsExcluded:            b.Status == engine.StatusExcluded,
			HasError:              b.Status == engine.StatusError,
		}
		if b.Category != nil {
			detail.Category = string(*b.Category)
		}
		detail.Quarter = string(b.Quarter)

		switch b.Status {
		case engine.StatusExcluded:
			detail.Note = "EXCLUDED: " + b.ExcludedReason
		case engine.StatusExempt:
			detail.Note = "EXEMPT: " + b.ExemptionReason
		case engine.StatusError:
			detail.Note = "ERROR: " + b.Error
		}
		if b.EmissionSource == "default_factor" && detail.Note == "" {
			detail.Note = "Used default emission factor (no measured value)"
		}
		if b.PaidCarbonEUR > 0 {
			if detail.Note != "" {
				detail.Note += "; "
			}
			detail.Note += fmt.Sprintf("Carbon credit applied: %.4f EUR (%.4f tCO2e)", b.PaidCarbonEUR, b.CreditEmission)
		}
		out.Batches = append(out.Batches, detail)
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func renderText(w io.Writer, result *engine.CalculationResult, cfg *config.Config) error {
	var buf bytes.Buffer

	buf.WriteString("============================================================\n")
	buf.WriteString("      CBAM 碳边境调节机制合规计算报告\n")
	buf.WriteString("============================================================\n\n")

	if len(result.Warnings) > 0 {
		buf.WriteString("【数据警告】\n")
		for _, w := range result.Warnings {
			buf.WriteString(fmt.Sprintf("  ⚠ %s\n", w))
		}
		buf.WriteString("\n")
	}
	if len(result.Errors) > 0 {
		buf.WriteString("【计算错误】\n")
		for _, e := range result.Errors {
			buf.WriteString(fmt.Sprintf("  ✗ %s\n", e))
		}
		buf.WriteString("\n")
	}

	buf.WriteString(fmt.Sprintf("免费配额折减比例: %.2f%%\n", cfg.FreeAllocationRate*100))
	buf.WriteString(fmt.Sprintf("小规模豁免阈值:   %.4f 吨/年·进口商\n\n", cfg.ExemptionThreshold))

	buf.WriteString("------------------ 总体汇总 ------------------\n")
	buf.WriteString(fmt.Sprintf("有效批次数:          %d\n", result.Totals.BatchCount))
	buf.WriteString(fmt.Sprintf("总进口重量:          %.4f 吨\n", result.Totals.TotalWeight))
	buf.WriteString(fmt.Sprintf("总嵌入碳排放:        %.4f 吨CO2e\n", result.Totals.TotalEmission))
	buf.WriteString(fmt.Sprintf("应缴碳排放总量:      %.4f 吨CO2e\n", result.Totals.TotalPayable))
	buf.WriteString(fmt.Sprintf("应缴碳关税总额:      %.2f EUR\n", result.Totals.TotalCost))
	buf.WriteString("\n")

	if len(result.ByQuarter) > 0 {
		buf.WriteString("------------------ 按季度汇总 ------------------\n")
		buf.WriteString(fmt.Sprintf("%-8s %-10s %-18s %-18s %-15s\n",
			"季度", "批次数", "总重量(吨)", "嵌入排放(tCO2e)", "成本(EUR)"))
		buf.WriteString(strings.Repeat("-", 70) + "\n")
		for _, s := range result.ByQuarter {
			buf.WriteString(fmt.Sprintf("%-8s %-10d %-18.4f %-18.4f %-15.2f\n",
				s.GroupKey, s.BatchCount, s.TotalWeight, s.TotalEmission, s.TotalCost))
		}
		buf.WriteString("\n")
	}

	if len(result.ByCategory) > 0 {
		buf.WriteString("------------------ 按商品类别汇总 ------------------\n")
		buf.WriteString(fmt.Sprintf("%-20s %-10s %-18s %-18s %-15s\n",
			"类别", "批次数", "总重量(吨)", "嵌入排放(tCO2e)", "成本(EUR)"))
		buf.WriteString(strings.Repeat("-", 82) + "\n")
		for _, s := range result.ByCategory {
			buf.WriteString(fmt.Sprintf("%-20s %-10d %-18.4f %-18.4f %-15.2f\n",
				s.GroupKey, s.BatchCount, s.TotalWeight, s.TotalEmission, s.TotalCost))
		}
		buf.WriteString("\n")
	}

	if len(result.BySupplier) > 0 {
		buf.WriteString("------------------ 按供应商汇总 ------------------\n")
		buf.WriteString(fmt.Sprintf("%-25s %-10s %-18s %-18s %-15s\n",
			"供应商", "批次数", "总重量(吨)", "嵌入排放(tCO2e)", "成本(EUR)"))
		buf.WriteString(strings.Repeat("-", 87) + "\n")
		for _, s := range result.BySupplier {
			buf.WriteString(fmt.Sprintf("%-25s %-10d %-18.4f %-18.4f %-15.2f\n",
				truncate(s.GroupKey, 24), s.BatchCount, s.TotalWeight, s.TotalEmission, s.TotalCost))
		}
		buf.WriteString("\n")
	}

	buf.WriteString("------------------ 批次明细 ------------------\n")
	buf.WriteString(fmt.Sprintf("%-12s %-12s %-10s %-20s %-12s %-8s %-14s %-14s %-12s %s\n",
		"批次号", "HS编码", "状态", "类别/备注", "原产国", "季度",
		"嵌入排放(t)", "应缴排放(t)", "成本(EUR)", "来源"))
	buf.WriteString(strings.Repeat("-", 140) + "\n")

	sortedBatches := make([]engine.BatchCalculation, len(result.Batches))
	copy(sortedBatches, result.Batches)
	sort.Slice(sortedBatches, func(i, j int) bool {
		return sortedBatches[i].BatchID < sortedBatches[j].BatchID
	})

	for _, b := range sortedBatches {
		status := string(b.Status)
		cat := b.CategoryName
		note := ""
		switch b.Status {
		case engine.StatusExcluded:
			note = b.ExcludedReason
		case engine.StatusExempt:
			note = b.ExemptionReason
		case engine.StatusError:
			note = b.Error
		}
		displayCat := cat
		if note != "" {
			displayCat = truncate(note, 19)
		}
		src := b.EmissionSource
		if src == "default_factor" {
			src = "默认因子"
		} else if src == "measured" {
			src = "实测"
		}

		buf.WriteString(fmt.Sprintf("%-12s %-12s %-10s %-20s %-12s %-8s %-14.4f %-14.4f %-12.2f %s\n",
			truncate(b.BatchID, 11),
			b.HSCode,
			status,
			truncate(displayCat, 19),
			b.OriginCountry,
			b.Quarter,
			b.TotalEmbeddedEmission,
			b.PayableEmission,
			b.CostEUR,
			src,
		))

		if len(b.PrecursorEmissions) > 0 {
			for _, p := range b.PrecursorEmissions {
				buf.WriteString(fmt.Sprintf("    └ 前驱物 %s 比例=%.3f 排放=%.4f tCO2e\n",
					p.HSCode, p.Ratio, p.TotalEmission))
			}
		}
		if b.PaidCarbonEUR > 0 {
			buf.WriteString(fmt.Sprintf("    └ 原产国已缴抵扣: %.4f %s × %.4f = %.2f EUR → 抵 %.4f tCO2e\n",
				b.PaidCarbonInOrigin, b.PaidCarbonCurrencyOut, b.ExchangeRate, b.PaidCarbonEUR, b.CreditEmission))
		}
		if b.IsExempt {
			buf.WriteString(fmt.Sprintf("    └ %s\n", b.ExemptionReason))
		}
	}

	buf.WriteString("\n============================================================\n")
	buf.WriteString("报告结束\n")
	buf.WriteString("============================================================\n")

	_, err := io.Copy(w, &buf)
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n-1]) + "…"
}
