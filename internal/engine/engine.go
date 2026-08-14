package engine

import (
	"fmt"
	"math"
	"sort"

	"cbamcalc/internal/config"
	"cbamcalc/internal/declaration"
)

type EmissionSource int

const (
	SourceDefault EmissionSource = iota
	SourceMeasured
)

func (s EmissionSource) String() string {
	switch s {
	case SourceMeasured:
		return "measured"
	default:
		return "default_factor"
	}
}

type BatchStatus string

const (
	StatusOK        BatchStatus = "ok"
	StatusExcluded  BatchStatus = "excluded"
	StatusExempt    BatchStatus = "exempt"
	StatusError     BatchStatus = "error"
)

type PrecursorContribution struct {
	HSCode           string  `json:"hs_code"`
	Ratio            float64 `json:"ratio"`
	DirectEmission   float64 `json:"direct_emission_tco2e"`
	IndirectEmission float64 `json:"indirect_emission_tco2e"`
	TotalEmission    float64 `json:"total_emission_tco2e"`
	Source           string  `json:"source"`
}

type BatchCalculation struct {
	BatchID             string                  `json:"batch_id"`
	HSCode              string              `json:"hs_code"`
	Status              BatchStatus           `json:"status"`
	Category            *config.Category       `json:"category,omitempty"`
	CategoryName        string                `json:"category_name,omitempty"`
	ExcludedReason      string                `json:"excluded_reason,omitempty"`
	Error               string                `json:"error,omitempty"`

	WeightTonnes        float64               `json:"weight_tonnes"`
	OriginCountry       string                `json:"origin_country"`
	Importer            string                `json:"importer"`
	Supplier            string                `json:"supplier,omitempty"`
	DeclarationDate     string                `json:"declaration_date"`
	Quarter             config.Quarter        `json:"quarter,omitempty"`

	DirectEmission      float64               `json:"direct_emission_tco2e"`
	IndirectEmission    float64               `json:"indirect_emission_tco2e"`
	PrecursorEmissions  []PrecursorContribution `json:"precursor_emissions,omitempty"`
	TotalEmbeddedEmission float64             `json:"total_embedded_emission_tco2e"`
	EmissionSource      string                `json:"emission_source"`

	FreeAllocationRate  float64               `json:"free_allocation_rate"`
	EmissionAfterFree   float64               `json:"emission_after_free_allocation_tco2e"`

	RawPaidCarbonAmount   *float64            `json:"-"`
	RawPaidCarbonCurrency *string             `json:"-"`
	PaidCarbonInOrigin    float64             `json:"paid_carbon_in_origin,omitempty"`
	PaidCarbonCurrencyOut string              `json:"paid_carbon_currency,omitempty"`
	ExchangeRate          float64             `json:"exchange_rate,omitempty"`
	PaidCarbonEUR         float64             `json:"paid_carbon_eur,omitempty"`
	CreditEmission        float64             `json:"credit_emission_tco2e,omitempty"`

	PayableEmission     float64               `json:"payable_emission_tco2e"`
	CarbonPrice         float64               `json:"carbon_price_eur_per_t"`
	CostEUR             float64               `json:"cost_eur"`

	IsExempt            bool                  `json:"is_exempt"`
	ExemptionReason     string                `json:"exemption_reason,omitempty"`
	ImporterYearlyTotal float64               `json:"importer_yearly_total_tonnes,omitempty"`
}

type GroupSummary struct {
	GroupKey          string  `json:"group_key"`
	BatchCount        int     `json:"batch_count"`
	TotalWeight       float64 `json:"total_weight_tonnes"`
	TotalEmission     float64 `json:"total_embedded_emission_tco2e"`
	TotalPayable      float64 `json:"total_payable_emission_tco2e"`
	TotalCost         float64 `json:"total_cost_eur"`
}

type CalculationResult struct {
	Batches          []BatchCalculation   `json:"batches"`
	ByQuarter        []GroupSummary       `json:"summary_by_quarter"`
	ByCategory       []GroupSummary       `json:"summary_by_category"`
	BySupplier       []GroupSummary       `json:"summary_by_supplier"`
	Totals           GroupSummary         `json:"totals"`
	Warnings         []string             `json:"warnings,omitempty"`
	Errors           []string             `json:"errors,omitempty"`
	HasFatalError    bool                 `json:"has_fatal_error"`
}

type Engine struct {
	cfg    *config.Config
	strict bool
}

func NewEngine(cfg *config.Config, strict bool) *Engine {
	return &Engine{cfg: cfg, strict: strict}
}

func (e *Engine) Calculate(pr *declaration.ParseResult) (*CalculationResult, error) {
	result := &CalculationResult{}
	for _, w := range pr.Warnings {
		result.Warnings = append(result.Warnings, fmt.Sprintf("[%s] %s", w.BatchID, w.Message))
	}

	for i := range pr.Declarations {
		bc := e.calcBatch(&pr.Declarations[i])
		result.Batches = append(result.Batches, bc)
		if bc.Status == StatusError {
			result.Errors = append(result.Errors, fmt.Sprintf("[%s] %s", bc.BatchID, bc.Error))
			if e.strict {
				result.HasFatalError = true
			}
		}
	}

	if result.HasFatalError {
		return result, fmt.Errorf("fatal errors during calculation (strict mode)")
	}

	e.applyExemptions(result)
	e.calcPayablesAndCosts(result)
	e.buildSummaries(result)

	return result, nil
}

func (e *Engine) calcBatch(d *declaration.Declaration) BatchCalculation {
	bc := BatchCalculation{
		BatchID:              d.BatchID,
		HSCode:               d.HSCode,
		WeightTonnes:         d.WeightTonnes,
		OriginCountry:        d.OriginCountry,
		Importer:             d.Importer,
		Supplier:             d.Supplier,
		DeclarationDate:      d.DeclarationDate,
		Status:               StatusOK,
		FreeAllocationRate:   e.cfg.FreeAllocationRate,
		RawPaidCarbonAmount:  d.PaidCarbonAmount,
		RawPaidCarbonCurrency: d.PaidCarbonCurrency,
	}

	cat, ok := e.cfg.CategoryForHS(d.HSCode)
	if !ok {
		bc.Status = StatusExcluded
		bc.ExcludedReason = fmt.Sprintf("HS code %s not in regulated categories", d.HSCode)
		return bc
	}
	bc.Category = &cat
	if cc, ok := e.cfg.Categories[cat]; ok {
		bc.CategoryName = cc.Name
		if bc.CategoryName == "" {
			bc.CategoryName = string(cat)
		}
	} else {
		bc.CategoryName = string(cat)
	}

	q, err := d.Quarter()
	if err != nil {
		bc.Status = StatusError
		bc.Error = fmt.Sprintf("invalid declaration date: %v", err)
		return bc
	}
	bc.Quarter = q

	if d.MeasuredIntensity != nil {
		bc.EmissionSource = SourceMeasured.String()
		bc.TotalEmbeddedEmission = d.WeightTonnes * (*d.MeasuredIntensity)
		bc.DirectEmission = bc.TotalEmbeddedEmission
		bc.IndirectEmission = 0
	} else {
		ef, ok := e.cfg.GetEmissionFactor(cat, d.OriginCountry)
		if !ok {
			bc.Status = StatusError
			bc.Error = fmt.Sprintf("no default emission factor for category %s country %s", cat, d.OriginCountry)
			return bc
		}
		bc.EmissionSource = SourceDefault.String()
		bc.DirectEmission = d.WeightTonnes * ef.Direct
		bc.IndirectEmission = d.WeightTonnes * ef.Indirect
		bc.TotalEmbeddedEmission = bc.DirectEmission + bc.IndirectEmission

		precursors, precursorTotal := e.calcPrecursors(cat, d.WeightTonnes, d.OriginCountry, map[string]bool{})
		bc.PrecursorEmissions = precursors
		bc.TotalEmbeddedEmission += precursorTotal
	}

	return bc
}

func (e *Engine) calcPrecursors(cat config.Category, weight float64, country string, visited map[string]bool) ([]PrecursorContribution, float64) {
	cc, ok := e.cfg.Categories[cat]
	if !ok {
		return nil, 0
	}
	if len(cc.Precursors) == 0 {
		return nil, 0
	}

	catKey := string(cat) + "|" + country
	if visited[catKey] {
		return nil, 0
	}
	visited[catKey] = true
	defer delete(visited, catKey)

	var result []PrecursorContribution
	var total float64

	for _, p := range cc.Precursors {
		pcat, ok := e.cfg.CategoryForHS(p.HSCode)
		if !ok {
			continue
		}
		ef, ok := e.cfg.GetEmissionFactor(pcat, country)
		if !ok {
			continue
		}
		precursorWeight := weight * p.Ratio
		direct := precursorWeight * ef.Direct
		indirect := precursorWeight * ef.Indirect
		pTotal := direct + indirect

		_, subTotal := e.calcPrecursors(pcat, precursorWeight, country, visited)
		pTotal += subTotal

		result = append(result, PrecursorContribution{
			HSCode:           p.HSCode,
			Ratio:            p.Ratio,
			DirectEmission:   direct,
			IndirectEmission: indirect,
			TotalEmission:    pTotal,
			Source:           SourceDefault.String(),
		})
		total += pTotal
	}

	return result, total
}

func (e *Engine) applyExemptions(result *CalculationResult) {
	importerTotals := map[string]float64{}
	for i := range result.Batches {
		b := &result.Batches[i]
		if b.Status != StatusOK {
			continue
		}
		importerTotals[b.Importer] += b.WeightTonnes
	}

	for i := range result.Batches {
		b := &result.Batches[i]
		if b.Status != StatusOK {
			continue
		}
		yearlyTotal := importerTotals[b.Importer]
		b.ImporterYearlyTotal = yearlyTotal
		if yearlyTotal < e.cfg.ExemptionThreshold {
			b.Status = StatusExempt
			b.IsExempt = true
			b.ExemptionReason = fmt.Sprintf(
				"importer yearly total %.4f tonnes below threshold %.4f tonnes",
				yearlyTotal, e.cfg.ExemptionThreshold,
			)
		}
	}
}

func (e *Engine) calcPayablesAndCosts(result *CalculationResult) {
	for i := range result.Batches {
		b := &result.Batches[i]
		if b.Status != StatusOK {
			continue
		}

		b.EmissionAfterFree = b.TotalEmbeddedEmission * (1 - e.cfg.FreeAllocationRate)

		creditEmission := e.calcCredit(b)
		b.CreditEmission = creditEmission

		b.PayableEmission = math.Max(0, b.EmissionAfterFree-creditEmission)

		price := e.cfg.CarbonPrices[b.Quarter]
		b.CarbonPrice = price
		b.CostEUR = b.PayableEmission * price
	}
}

func (e *Engine) calcCredit(b *BatchCalculation) float64 {
	if b.RawPaidCarbonAmount == nil || *b.RawPaidCarbonAmount <= 0 {
		return 0
	}
	if b.RawPaidCarbonCurrency == nil {
		return 0
	}

	paidAmount := *b.RawPaidCarbonAmount
	paidCurrency := *b.RawPaidCarbonCurrency
	b.PaidCarbonInOrigin = paidAmount
	b.PaidCarbonCurrencyOut = paidCurrency

	rate, ok := e.cfg.ExchangeRates[paidCurrency]
	if !ok {
		return 0
	}
	b.ExchangeRate = rate

	paidEUR := paidAmount * rate
	b.PaidCarbonEUR = paidEUR

	price := e.cfg.CarbonPrices[b.Quarter]
	if price <= 0 {
		return 0
	}

	return paidEUR / price
}

func (e *Engine) buildSummaries(result *CalculationResult) {
	quarterMap := map[string]*GroupSummary{}
	categoryMap := map[string]*GroupSummary{}
	supplierMap := map[string]*GroupSummary{}

	incSummary := func(m map[string]*GroupSummary, key string, b *BatchCalculation) {
		s, ok := m[key]
		if !ok {
			s = &GroupSummary{GroupKey: key}
			m[key] = s
		}
		s.BatchCount++
		s.TotalWeight += b.WeightTonnes
		s.TotalEmission += b.TotalEmbeddedEmission
		s.TotalPayable += b.PayableEmission
		s.TotalCost += b.CostEUR
	}

	for _, b := range result.Batches {
		// Exemption removes the payable obligation, not the regulated gross activity.
		if b.Status == StatusOK || b.Status == StatusExempt {
			incSummary(quarterMap, string(b.Quarter), &b)
			incSummary(categoryMap, b.CategoryName, &b)
			supplierKey := b.Supplier
			if supplierKey == "" {
				supplierKey = "(unspecified)"
			}
			incSummary(supplierMap, supplierKey, &b)

			result.Totals.BatchCount++
			result.Totals.TotalWeight += b.WeightTonnes
			result.Totals.TotalEmission += b.TotalEmbeddedEmission
			result.Totals.TotalPayable += b.PayableEmission
			result.Totals.TotalCost += b.CostEUR
		}
	}

	result.ByQuarter = sortedSummaries(quarterMap)
	result.ByCategory = sortedSummaries(categoryMap)
	result.BySupplier = sortedSummaries(supplierMap)
}

func sortedSummaries(m map[string]*GroupSummary) []GroupSummary {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]GroupSummary, 0, len(keys))
	for _, k := range keys {
		out = append(out, *m[k])
	}
	return out
}
