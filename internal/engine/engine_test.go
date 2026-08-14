package engine

import (
	"math"
	"testing"

	"cbamcalc/internal/config"
	"cbamcalc/internal/declaration"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) < tol
}

const (
	catA config.Category = "catA"
	catB config.Category = "catB"
	catC config.Category = "catC"
)

func buildTestConfig() *config.Config {
	return &config.Config{
		HSCodeMapping: map[string]config.Category{
			"111": catA,
			"222": catB,
			"333": catC,
			"999": catA,
			"000": catC,
		},
		Categories: map[config.Category]config.CategoryConfig{
			catA: {
				Name: "A类商品",
				EmissionFactors: map[string]config.EmissionFactor{
					"default": {Direct: 1.0, Indirect: 0.5},
					"X1":    {Direct: 2.0, Indirect: 1.0},
				},
				Precursors: []config.PrecursorEntry{
					{HSCode: "222", Ratio: 0.5},
				},
			},
			catB: {
				Name: "B类前驱",
				EmissionFactors: map[string]config.EmissionFactor{
					"default": {Direct: 2.0, Indirect: 1.0},
					"X1":      {Direct: 3.0, Indirect: 1.5},
				},
				Precursors: []config.PrecursorEntry{
					{HSCode: "333", Ratio: 0.3},
				},
			},
			catC: {
				Name: "C类二级前驱",
				EmissionFactors: map[string]config.EmissionFactor{
					"default": {Direct: 0.5, Indirect: 0.2},
					"X1":      {Direct: 0.6, Indirect: 0.3},
				},
			},
		},
		FreeAllocationRate: 0.3,
		CarbonPrices: map[config.Quarter]float64{
			config.Q1: 50.0,
			config.Q2: 60.0,
			config.Q3: 70.0,
			config.Q4: 80.0,
		},
		ExchangeRates: map[string]float64{
			"EUR": 1.0,
			"USD": 0.9,
			"XXX": 0.5,
		},
		ExemptionThreshold: 50.0,
	}
}

func ptrFloat(v float64) *float64 {
	return &v
}

func ptrString(s string) *string {
	return &s
}

func TestPrecursorMultiLayerCalculation(t *testing.T) {
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)

	d := declaration.Declaration{
		BatchID:         "P1",
		HSCode:          "111",
		WeightTonnes:    100.0,
		OriginCountry:   "X1",
		Importer:        "IMP1",
		DeclarationDate: "2026-01-15",
		Supplier:      "SUPA",
	}

	pr := &declaration.ParseResult{Declarations: []declaration.Declaration{d}}
	res, err := eng.Calculate(pr)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Batches) != 1 {
		t.Fatalf("expected 1 batch, got %d", len(res.Batches))
	}
	b := res.Batches[0]

	// 手工计算：
	// A本身: 100*(2+1) = 300
	// B(前驱, weight=50, 自己: 50*(3+1.5) = 225; 加上C前驱: weight=15*(0.6+0.3)=13.5
	// 合计 300 + 225 + 13.5 = 538.5
	expected := 300.0 + 225.0 + 13.5
	if !almostEqual(b.TotalEmbeddedEmission, expected, 0.0001) {
		t.Errorf("TotalEmbeddedEmission = %.4f, expected %.4f", b.TotalEmbeddedEmission, expected)
	}
	expectedDirect := 100.0 * 2.0
	if !almostEqual(b.DirectEmission, expectedDirect, 0.0001) {
		t.Errorf("DirectEmission = %.4f, expected %.4f", b.DirectEmission, expectedDirect)
	}
	expectedIndirect := 100.0 * 1.0
	if !almostEqual(b.IndirectEmission, expectedIndirect, 0.0001) {
		t.Errorf("IndirectEmission = %.4f, expected %.4f", b.IndirectEmission, expectedIndirect)
	}
	if len(b.PrecursorEmissions) != 1 {
		t.Fatalf("expected 1 precursor (B), got %d", len(b.PrecursorEmissions))
	}

	// B层贡献 = 225 + 13.5 = 238.5
	if !almostEqual(b.PrecursorEmissions[0].TotalEmission, 238.5, 0.0001) {
		t.Errorf("precursor total = %.4f, expected 238.5", b.PrecursorEmissions[0].TotalEmission)
	}

	// free 70%: 538.5 * 0.7 = 376.95
	expectedAfterFree := 538.5 * 0.7
	if !almostEqual(b.EmissionAfterFree, expectedAfterFree, 0.0001) {
		t.Errorf("EmissionAfterFree = %.4f, expected %.4f", b.EmissionAfterFree, expectedAfterFree)
	}

	// payable = afterFree, 无抵扣 → 一样
	if !almostEqual(b.PayableEmission, expectedAfterFree, 0.0001) {
		t.Errorf("PayableEmission = %.4f, expected %.4f", b.PayableEmission, expectedAfterFree)
	}

	// Q1碳价 50
	if !almostEqual(b.CarbonPrice, 50.0, 0.0001) {
		t.Errorf("CarbonPrice = %.2f, expected 50.0", b.CarbonPrice)
	}
	expectedCost := expectedAfterFree * 50.0
	if !almostEqual(b.CostEUR, expectedCost, 0.01) {
		t.Errorf("CostEUR = %.2f, expected %.2f", b.CostEUR, expectedCost)
	}
}

func TestMeasuredIntensityOverridesDefault(t *testing.T) {
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)

	mi := 5.0
	d := declaration.Declaration{
		BatchID:           "M1",
		HSCode:            "111",
		WeightTonnes:      50.0,
		OriginCountry:     "X1",
		MeasuredIntensity: &mi,
		Importer:          "IMP2",
		DeclarationDate: "2026-05-20",
	}

	pr := &declaration.ParseResult{Declarations: []declaration.Declaration{d}}
	res, _ := eng.Calculate(pr)
	b := res.Batches[0]

	// 有实测值时: 50 * 5 = 250
	expected := 250.0
	if !almostEqual(b.TotalEmbeddedEmission, expected, 0.0001) {
		t.Errorf("TotalEmbeddedEmission = %.4f, expected %.4f", b.TotalEmbeddedEmission, expected)
	}
	if b.EmissionSource != "measured" {
		t.Errorf("EmissionSource = %q, expected \"measured\"", b.EmissionSource)
	}
	// 有实测值不应累加前驱物
	if len(b.PrecursorEmissions) != 0 {
		t.Errorf("expected no precursors with measured intensity, got %d", len(b.PrecursorEmissions))
	}
	// 间接排放为0, 直接排放=总排放
	if !almostEqual(b.DirectEmission, expected, 0.0001) || !almostEqual(b.IndirectEmission, 0, 0.0001) {
		t.Errorf("Direct=%.4f Indirect=%.4f, expected Direct=%.4f Indirect=0", b.DirectEmission, b.IndirectEmission, expected)
	}
}

func TestYearlyExemptionBelowThreshold(t *testing.T) {
	cfg := buildTestConfig()
	// 阈值 50 吨，小进口商两批合计 40 吨，应整体豁免
	eng := NewEngine(cfg, false)

	ds := []declaration.Declaration{
		{
			BatchID: "E1", HSCode: "111", WeightTonnes: 20.0,
			OriginCountry: "X1", Importer: "SMALL-IMP", DeclarationDate: "2026-02-01",
		},
		{
			BatchID: "E2", HSCode: "333", WeightTonnes: 20.0,
			OriginCountry: "X1", Importer: "SMALL-IMP", DeclarationDate: "2026-06-15",
		},
	}

	pr := &declaration.ParseResult{Declarations: ds}
	res, _ := eng.Calculate(pr)

	for i := range res.Batches {
		b := res.Batches[i]
		if b.Status != StatusExempt {
			t.Errorf("batch %s: Status = %q, expected \"exempt\"", b.BatchID, b.Status)
		}
		if !b.IsExempt {
			t.Errorf("batch %s: IsExempt = false, expected true", b.BatchID)
		}
		if !almostEqual(b.PayableEmission, 0, 0.0001) {
			t.Errorf("batch %s: PayableEmission = %.4f, expected 0", b.BatchID, b.PayableEmission)
		}
		if !almostEqual(b.CostEUR, 0, 0.01) {
			t.Errorf("batch %s: CostEUR = %.2f, expected 0", b.BatchID, b.CostEUR)
		}
	}
}

func TestQuarterCarbonPrices(t *testing.T) {
	cfg := buildTestConfig()
	// 测试4个季度的碳价取对
	eng := NewEngine(cfg, false)
	mi := 1.0
	ds := []declaration.Declaration{
		{BatchID: "Q1", HSCode: "333", WeightTonnes: 100, OriginCountry: "X1", Importer: "IMP-Q1", DeclarationDate: "2026-01-10", MeasuredIntensity: &mi},
		{BatchID: "Q2", HSCode: "333", WeightTonnes: 100, OriginCountry: "X1", Importer: "IMP-Q2", DeclarationDate: "2026-04-10", MeasuredIntensity: &mi},
		{BatchID: "Q3", HSCode: "333", WeightTonnes: 100, OriginCountry: "X1", Importer: "IMP-Q3", DeclarationDate: "2026-07-10", MeasuredIntensity: &mi},
		{BatchID: "Q4", HSCode: "333", WeightTonnes: 100, OriginCountry: "X1", Importer: "IMP-Q4", DeclarationDate: "2026-10-10", MeasuredIntensity: &mi},
	}
	pr := &declaration.ParseResult{Declarations: ds}
	res, _ := eng.Calculate(pr)

	expectedPrices := map[string]float64{"Q1": 50, "Q2": 60, "Q3": 70, "Q4": 80}
	expectedCosts := map[string]float64{
		"Q1": 100 * 1.0 * 0.7 * 50,
		"Q2": 100 * 1.0 * 0.7 * 60,
		"Q3": 100 * 1.0 * 0.7 * 70,
		"Q4": 100 * 1.0 * 0.7 * 80,
	}
	for _, b := range res.Batches {
		expPrice := expectedPrices[b.BatchID]
		if !almostEqual(b.CarbonPrice, expPrice, 0.0001) {
			t.Errorf("%s CarbonPrice = %.2f, expected %.2f", b.BatchID, b.CarbonPrice, expPrice)
		}
		expCost := expectedCosts[b.BatchID]
		if !almostEqual(b.CostEUR, expCost, 0.01) {
			t.Errorf("%s CostEUR = %.2f, expected %.2f", b.BatchID, b.CostEUR, expCost)
		}
		// 验证Quarter字段
		expQ := config.Quarter(b.BatchID)
		if b.Quarter != expQ {
			t.Errorf("%s Quarter = %q, expected %q", b.BatchID, b.Quarter, expQ)
		}
	}
}

func TestCarbonCreditDeduction(t *testing.T) {
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)
	// 已缴 900 XXX = 900 * 0.5 = 450 EUR → 450 / 60 (Q2碳价) = 7.5 tCO2e 抵扣
	paid := 900.0
	ccy := "XXX"
	mi := 2.0
	d := declaration.Declaration{
		BatchID:             "C1",
		HSCode:              "333",
		WeightTonnes:        100.0,
		OriginCountry:       "X1",
		MeasuredIntensity:   &mi,
		PaidCarbonAmount:   &paid,
		PaidCarbonCurrency: &ccy,
		Importer:            "IMP-CRED",
		DeclarationDate: "2026-04-15",
	}
	pr := &declaration.ParseResult{Declarations: []declaration.Declaration{d}}
	res, _ := eng.Calculate(pr)
	b := res.Batches[0]

	totalEm := 100 * 2.0  // 200
	afterFree := totalEm * 0.7  // 140
	credit := 7.5
	payable := 140 - 7.5  // 132.5
	cost := payable * 60.0  // 7950

	if !almostEqual(b.TotalEmbeddedEmission, totalEm, 0.0001) {
		t.Errorf("Total = %.4f, expected %.4f", b.TotalEmbeddedEmission, totalEm)
	}
	if !almostEqual(b.EmissionAfterFree, afterFree, 0.0001) {
		t.Errorf("AfterFree = %.4f, expected %.4f", b.EmissionAfterFree, afterFree)
	}
	if !almostEqual(b.PaidCarbonEUR, 450.0, 0.0001) {
		t.Errorf("PaidCarbonEUR = %.4f, expected 450", b.PaidCarbonEUR)
	}
	if !almostEqual(b.CreditEmission, credit, 0.0001) {
		t.Errorf("CreditEmission = %.4f, expected %.4f", b.CreditEmission, credit)
	}
	if !almostEqual(b.PayableEmission, payable, 0.0001) {
		t.Errorf("PayableEmission = %.4f, expected %.4f", b.PayableEmission, payable)
	}
	if !almostEqual(b.CostEUR, cost, 0.01) {
		t.Errorf("CostEUR = %.2f, expected %.2f", b.CostEUR, cost)
	}
}

func TestExcludedHSCode(t *testing.T) {
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)
	d := declaration.Declaration{
		BatchID: "X1", HSCode: "XXXX", WeightTonnes: 100, OriginCountry: "X1",
		Importer: "IMP-EXCL", DeclarationDate: "2026-01-01",
	}
	pr := &declaration.ParseResult{Declarations: []declaration.Declaration{d}}
	res, _ := eng.Calculate(pr)
	b := res.Batches[0]
	if b.Status != StatusExcluded {
		t.Errorf("Status = %q, expected \"excluded\"", b.Status)
	}
	if !almostEqual(b.TotalEmbeddedEmission, 0, 0.0001) {
		t.Errorf("TotalEmbedded should be 0 for excluded, got %.4f", b.TotalEmbeddedEmission)
	}
	if !almostEqual(b.PayableEmission, 0, 0.0001) {
		t.Errorf("Payable should be 0 for excluded, got %.4f", b.PayableEmission)
	}
	if !almostEqual(b.CostEUR, 0, 0.01) {
		t.Errorf("Cost should be 0 for excluded, got %.2f", b.CostEUR)
	}
	if b.ExcludedReason == "" {
		t.Error("ExcludedReason should not be empty")
	}
}

func TestCreditCappingAtZero(t *testing.T) {
	// 原产国已缴的碳量大于应缴，Payable不能为负
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)
	mi := 1.0
	paid := 10000.0 // 10000 * 0.9 = 9000 EUR / 50 = 180 t抵扣，超过 70*0.7 = 49 应缴
	ccy := "USD"
	d := declaration.Declaration{
		BatchID: "Z1", HSCode: "333", WeightTonnes: 100, OriginCountry: "X1",
		MeasuredIntensity: &mi,
		PaidCarbonAmount: &paid, PaidCarbonCurrency: &ccy,
		Importer: "IMP-CAP", DeclarationDate: "2026-02-01",
	}
	pr := &declaration.ParseResult{Declarations: []declaration.Declaration{d}}
	res, _ := eng.Calculate(pr)
	b := res.Batches[0]
	if b.PayableEmission < 0 {
		t.Errorf("PayableEmission = %.4f, should be >= 0", b.PayableEmission)
	}
	if !almostEqual(b.PayableEmission, 0, 0.0001) {
		t.Errorf("PayableEmission should be capped at 0, got %.4f", b.PayableEmission)
	}
	if !almostEqual(b.CostEUR, 0, 0.01) {
		t.Errorf("Cost should be 0 when credit exceeds payable, got %.2f", b.CostEUR)
	}
}

func TestDeterministicResult(t *testing.T) {
	cfg := buildTestConfig()
	eng := NewEngine(cfg, false)

	ds := []declaration.Declaration{
		{BatchID: "D1", HSCode: "111", WeightTonnes: 200, OriginCountry: "default", Importer: "IMP-DET1", DeclarationDate: "2026-03-01", Supplier: "S1"},
		{BatchID: "D2", HSCode: "222", WeightTonnes: 80, OriginCountry: "X1", Importer: "IMP-DET2", DeclarationDate: "2026-06-01", Supplier: "S2"},
		{BatchID: "D3", HSCode: "XXXX", WeightTonnes: 50, OriginCountry: "X1", Importer: "IMP-DET3", DeclarationDate: "2026-09-01", Supplier: "S3"},
		{BatchID: "D4", HSCode: "000", WeightTonnes: 30, OriginCountry: "X1", Importer: "IMP-DET4", DeclarationDate: "2026-12-01", Supplier: "S4"},
	}
	pr := &declaration.ParseResult{Declarations: ds}

	first, _ := eng.Calculate(pr)
	for i := 0; i < 9; i++ {
		again, _ := eng.Calculate(pr)
		for j := range first.Batches {
			f := first.Batches[j]
			a := again.Batches[j]
			if f.TotalEmbeddedEmission != a.TotalEmbeddedEmission ||
				f.PayableEmission != a.PayableEmission ||
				f.CostEUR != a.CostEUR ||
				f.Status != a.Status {
				t.Errorf("run %d batch %s not deterministic: %+v vs %+v", i+2, f.BatchID, f, a)
			}
		}
	}
}
