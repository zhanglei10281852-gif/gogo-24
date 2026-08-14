package engine_test

import (
	"testing"

	"cbamcalc/internal/config"
	"cbamcalc/internal/declaration"
	"cbamcalc/internal/engine"
)

const (
	regulated config.Category = "regulated"
	noFactor  config.Category = "no_factor"
)

func summaryConfig() *config.Config {
	return &config.Config{
		HSCodeMapping: map[string]config.Category{
			"100": regulated,
			"200": noFactor,
		},
		Categories: map[config.Category]config.CategoryConfig{
			regulated: {
				Name: "Metals",
				EmissionFactors: map[string]config.EmissionFactor{
					"default": {Direct: 1},
				},
			},
			noFactor: {
				Name: "Missing factor",
				EmissionFactors: map[string]config.EmissionFactor{
					"FR": {Direct: 1},
				},
			},
		},
		FreeAllocationRate: 0.25,
		CarbonPrices: map[config.Quarter]float64{
			config.Q1: 100,
			config.Q2: 110,
			config.Q3: 120,
			config.Q4: 130,
		},
		ExchangeRates:      map[string]float64{"EUR": 1},
		ExemptionThreshold: 50,
	}
}

func summaryDeclarations() *declaration.ParseResult {
	okIntensity := 2.0
	exemptIntensity := 3.0
	return &declaration.ParseResult{Declarations: []declaration.Declaration{
		{BatchID: "OK-1", HSCode: "100", WeightTonnes: 60, OriginCountry: "DE", MeasuredIntensity: &okIntensity, Importer: "large", Supplier: "Supplier A", DeclarationDate: "2026-01-15"},
		{BatchID: "EXEMPT-1", HSCode: "100", WeightTonnes: 20, OriginCountry: "DE", MeasuredIntensity: &exemptIntensity, Importer: "small", Supplier: "Supplier B", DeclarationDate: "2026-04-15"},
		{BatchID: "EXCLUDED-1", HSCode: "999", WeightTonnes: 900, OriginCountry: "DE", Importer: "outside", Supplier: "Outside supplier", DeclarationDate: "2026-07-15"},
		{BatchID: "ERROR-1", HSCode: "200", WeightTonnes: 800, OriginCountry: "US", Importer: "broken", Supplier: "Broken supplier", DeclarationDate: "2026-10-15"},
	}}
}

func findSummary(t *testing.T, summaries []engine.GroupSummary, key string) engine.GroupSummary {
	t.Helper()
	for _, summary := range summaries {
		if summary.GroupKey == key {
			return summary
		}
	}
	t.Fatalf("summary %q not found in %+v", key, summaries)
	return engine.GroupSummary{}
}

func assertSummary(t *testing.T, got engine.GroupSummary, count int, weight, emission, payable, cost float64) {
	t.Helper()
	if got.BatchCount != count || got.TotalWeight != weight || got.TotalEmission != emission || got.TotalPayable != payable || got.TotalCost != cost {
		t.Fatalf("unexpected summary %+v; want count=%d weight=%.1f emission=%.1f payable=%.1f cost=%.1f", got, count, weight, emission, payable, cost)
	}
}

func TestCalculateGrossSummariesIncludeExemptBatches(t *testing.T) {
	result, err := engine.NewEngine(summaryConfig(), false).Calculate(summaryDeclarations())
	if err != nil {
		t.Fatalf("Calculate returned an unexpected error: %v", err)
	}

	statuses := map[string]engine.BatchStatus{}
	for _, batch := range result.Batches {
		statuses[batch.BatchID] = batch.Status
		if batch.BatchID == "EXEMPT-1" && (batch.PayableEmission != 0 || batch.CostEUR != 0) {
			t.Fatalf("exempt batch has payable values: %+v", batch)
		}
	}
	if statuses["OK-1"] != engine.StatusOK || statuses["EXEMPT-1"] != engine.StatusExempt || statuses["EXCLUDED-1"] != engine.StatusExcluded || statuses["ERROR-1"] != engine.StatusError {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}

	assertSummary(t, result.Totals, 2, 80, 180, 90, 9000)
	if len(result.ByQuarter) != 2 || len(result.ByCategory) != 1 || len(result.BySupplier) != 2 {
		t.Fatalf("excluded/error batches leaked into groups: quarter=%+v category=%+v supplier=%+v", result.ByQuarter, result.ByCategory, result.BySupplier)
	}
	assertSummary(t, findSummary(t, result.ByQuarter, "Q1"), 1, 60, 120, 90, 9000)
	assertSummary(t, findSummary(t, result.ByQuarter, "Q2"), 1, 20, 60, 0, 0)
	assertSummary(t, findSummary(t, result.ByCategory, "Metals"), 2, 80, 180, 90, 9000)
	assertSummary(t, findSummary(t, result.BySupplier, "Supplier A"), 1, 60, 120, 90, 9000)
	assertSummary(t, findSummary(t, result.BySupplier, "Supplier B"), 1, 20, 60, 0, 0)
}
