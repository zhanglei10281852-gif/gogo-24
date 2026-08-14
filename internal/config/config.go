package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type Category string

const (
	CategoryIronSteel Category = "iron_steel"
	CategoryAluminum  Category = "aluminum"
	CategoryCement    Category = "cement"
	CategoryFertilizer Category = "fertilizer"
	CategoryElectricity Category = "electricity"
	CategoryHydrogen  Category = "hydrogen"
)

var AllCategories = []Category{
	CategoryIronSteel, CategoryAluminum, CategoryCement,
	CategoryFertilizer, CategoryElectricity, CategoryHydrogen,
}

type EmissionFactor struct {
	Direct   float64 `json:"direct"`
	Indirect float64 `json:"indirect"`
}

func (f EmissionFactor) Total() float64 {
	return f.Direct + f.Indirect
}

type PrecursorEntry struct {
	HSCode     string  `json:"hs_code"`
	Ratio      float64 `json:"ratio"`
}

type CategoryConfig struct {
	Name         string                     `json:"name"`
	EmissionFactors map[string]EmissionFactor `json:"emission_factors"`
	Precursors   []PrecursorEntry           `json:"precursors,omitempty"`
}

type Quarter string

const (
	Q1 Quarter = "Q1"
	Q2 Quarter = "Q2"
	Q3 Quarter = "Q3"
	Q4 Quarter = "Q4"
)

type Config struct {
	HSCodeMapping    map[string]Category      `json:"hs_code_mapping"`
	Categories       map[Category]CategoryConfig `json:"categories"`
	FreeAllocationRate float64                `json:"free_allocation_rate"`
	CarbonPrices     map[Quarter]float64      `json:"carbon_prices"`
	ExchangeRates    map[string]float64       `json:"exchange_rates"`
	ExemptionThreshold float64                `json:"exemption_threshold"`
}

func (c *Config) Validate() error {
	if c.FreeAllocationRate < 0 || c.FreeAllocationRate > 1 {
		return fmt.Errorf("free_allocation_rate must be between 0 and 1, got %v", c.FreeAllocationRate)
	}
	if c.ExemptionThreshold < 0 {
		return fmt.Errorf("exemption_threshold must be non-negative, got %v", c.ExemptionThreshold)
	}
	for hs, cat := range c.HSCodeMapping {
		if strings.TrimSpace(hs) == "" {
			return fmt.Errorf("empty HS code in mapping")
		}
		if _, ok := c.Categories[cat]; !ok {
			return fmt.Errorf("HS code %s maps to unknown category %s", hs, cat)
		}
	}
	for cat, cc := range c.Categories {
		if len(cc.EmissionFactors) == 0 {
			return fmt.Errorf("category %s has no emission factors", cat)
		}
		for country, ef := range cc.EmissionFactors {
			if ef.Direct < 0 {
				return fmt.Errorf("category %s country %s: direct emission factor negative", cat, country)
			}
			if ef.Indirect < 0 {
				return fmt.Errorf("category %s country %s: indirect emission factor negative", cat, country)
			}
		}
		for _, p := range cc.Precursors {
			if p.Ratio < 0 {
				return fmt.Errorf("category %s precursor %s: ratio negative", cat, p.HSCode)
			}
			if strings.TrimSpace(p.HSCode) == "" {
				return fmt.Errorf("category %s has precursor with empty HS code", cat)
			}
		}
	}
	for _, q := range []Quarter{Q1, Q2, Q3, Q4} {
		price, ok := c.CarbonPrices[q]
		if !ok {
			return fmt.Errorf("missing carbon price for quarter %s", q)
		}
		if price < 0 {
			return fmt.Errorf("carbon price for %s is negative: %v", q, price)
		}
	}
	for ccy, rate := range c.ExchangeRates {
		if rate <= 0 {
			return fmt.Errorf("exchange rate for %s must be positive, got %v", ccy, rate)
		}
	}
	return nil
}

func (c *Config) CategoryForHS(hs string) (Category, bool) {
	cat, ok := c.HSCodeMapping[hs]
	return cat, ok
}

func (c *Config) GetEmissionFactor(cat Category, country string) (EmissionFactor, bool) {
	cc, ok := c.Categories[cat]
	if !ok {
		return EmissionFactor{}, false
	}
	ef, ok := cc.EmissionFactors[country]
	if ok {
		return ef, true
	}
	ef, ok = cc.EmissionFactors["default"]
	return ef, ok
}

func LoadFromFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config json: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &cfg, nil
}
