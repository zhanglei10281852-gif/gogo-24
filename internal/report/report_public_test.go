package report_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"cbamcalc/internal/config"
	"cbamcalc/internal/declaration"
	"cbamcalc/internal/engine"
	"cbamcalc/internal/report"
)

func reportFixture(t *testing.T) (*engine.CalculationResult, *config.Config) {
	t.Helper()
	const (
		regulated config.Category = "regulated"
		noFactor  config.Category = "no_factor"
	)
	cfg := &config.Config{
		HSCodeMapping: map[string]config.Category{"100": regulated, "200": noFactor},
		Categories: map[config.Category]config.CategoryConfig{
			regulated: {Name: "Metals", EmissionFactors: map[string]config.EmissionFactor{"default": {Direct: 1}}},
			noFactor:  {Name: "Missing factor", EmissionFactors: map[string]config.EmissionFactor{"FR": {Direct: 1}}},
		},
		FreeAllocationRate: 0.25,
		CarbonPrices: map[config.Quarter]float64{
			config.Q1: 100,
			config.Q2: 110,
			config.Q3: 120,
			config.Q4: 130,
		},
		ExchangeRates: map[string]float64{"EUR": 1}, ExemptionThreshold: 50,
	}
	okIntensity, exemptIntensity := 2.0, 3.0
	input := &declaration.ParseResult{Declarations: []declaration.Declaration{
		{BatchID: "OK-1", HSCode: "100", WeightTonnes: 60, OriginCountry: "DE", MeasuredIntensity: &okIntensity, Importer: "large", Supplier: "Supplier A", DeclarationDate: "2026-01-15"},
		{BatchID: "EXEMPT-1", HSCode: "100", WeightTonnes: 20, OriginCountry: "DE", MeasuredIntensity: &exemptIntensity, Importer: "small", Supplier: "Supplier B", DeclarationDate: "2026-04-15"},
		{BatchID: "EXCLUDED-1", HSCode: "999", WeightTonnes: 900, OriginCountry: "DE", Importer: "outside", Supplier: "Outside supplier", DeclarationDate: "2026-07-15"},
		{BatchID: "ERROR-1", HSCode: "200", WeightTonnes: 800, OriginCountry: "US", Importer: "broken", Supplier: "Broken supplier", DeclarationDate: "2026-10-15"},
	}}
	result, err := engine.NewEngine(cfg, false).Calculate(input)
	if err != nil {
		t.Fatalf("Calculate returned an unexpected error: %v", err)
	}
	return result, cfg
}

func TestRenderJSONUsesGrossComplianceSummaries(t *testing.T) {
	result, cfg := reportFixture(t)
	var buf bytes.Buffer
	if err := report.Render(&buf, result, cfg, report.FormatJSON); err != nil {
		t.Fatalf("Render JSON: %v", err)
	}

	var got struct {
		Totals     engine.GroupSummary   `json:"totals"`
		ByQuarter  []engine.GroupSummary `json:"summary_by_quarter"`
		ByCategory []engine.GroupSummary `json:"summary_by_category"`
		BySupplier []engine.GroupSummary `json:"summary_by_supplier"`
		Batches    []struct {
			BatchID         string  `json:"batch_id"`
			Status          string  `json:"status"`
			PayableEmission float64 `json:"payable_emission_tco2e"`
			CostEUR         float64 `json:"cost_eur"`
		} `json:"batch_details"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("decode rendered JSON: %v\n%s", err, buf.String())
	}
	if got.Totals.BatchCount != 2 || got.Totals.TotalWeight != 80 || got.Totals.TotalEmission != 180 || got.Totals.TotalPayable != 90 || got.Totals.TotalCost != 9000 {
		t.Fatalf("JSON totals do not use gross compliance scope: %+v", got.Totals)
	}
	if len(got.ByQuarter) != 2 || len(got.ByCategory) != 1 || len(got.BySupplier) != 2 {
		t.Fatalf("JSON groups include the wrong statuses: quarter=%+v category=%+v supplier=%+v", got.ByQuarter, got.ByCategory, got.BySupplier)
	}
	for _, batch := range got.Batches {
		if batch.BatchID == "EXEMPT-1" {
			if batch.Status != "exempt" || batch.PayableEmission != 0 || batch.CostEUR != 0 {
				t.Fatalf("JSON exempt detail has payable values: %+v", batch)
			}
			return
		}
	}
	t.Fatal("JSON report omitted exempt batch detail")
}

func TestRenderTextUsesGrossComplianceSummaries(t *testing.T) {
	result, cfg := reportFixture(t)
	var buf bytes.Buffer
	if err := report.Render(&buf, result, cfg, report.FormatText); err != nil {
		t.Fatalf("Render text: %v", err)
	}
	text := buf.String()
	for _, want := range []string{
		"有效批次数:          2",
		"总进口重量:          80.0000 吨",
		"总嵌入碳排放:        180.0000 吨CO2e",
		"应缴碳排放总量:      90.0000 吨CO2e",
		"应缴碳关税总额:      9000.00 EUR",
		"Q2       1          20.0000",
		"Metals               2          80.0000",
		"Supplier B                1          20.0000",
		"EXEMPT-1     100          exempt",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text report missing %q\n%s", want, text)
		}
	}
	if strings.Contains(text, "Outside supplier") || strings.Contains(text, "Broken supplier") {
		t.Fatalf("excluded/error supplier leaked into summary output:\n%s", text)
	}
}
