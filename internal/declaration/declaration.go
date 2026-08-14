package declaration

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cbamcalc/internal/config"
)

type Declaration struct {
	BatchID             string     `json:"batch_id"`
	HSCode              string     `json:"hs_code"`
	WeightTonnes        float64    `json:"weight_tonnes"`
	OriginCountry       string     `json:"origin_country"`
	MeasuredIntensity   *float64   `json:"measured_intensity,omitempty"`
	PaidCarbonAmount    *float64   `json:"paid_carbon_amount,omitempty"`
	PaidCarbonCurrency  *string    `json:"paid_carbon_currency,omitempty"`
	Importer            string     `json:"importer"`
	DeclarationDate     string     `json:"declaration_date"`
	Supplier            string     `json:"supplier,omitempty"`

	parsedDate          *time.Time `json:"-"`
}

type ParseWarning struct {
	BatchID string `json:"batch_id"`
	Message string `json:"message"`
}

type ParseResult struct {
	Declarations []Declaration  `json:"declarations"`
	Warnings     []ParseWarning `json:"warnings"`
}

func (d *Declaration) Validate(strict bool) []string {
	var errs []string
	if strings.TrimSpace(d.BatchID) == "" {
		errs = append(errs, "batch_id is required")
	}
	if strings.TrimSpace(d.HSCode) == "" {
		errs = append(errs, "hs_code is required")
	}
	if d.WeightTonnes <= 0 || math.IsNaN(d.WeightTonnes) || math.IsInf(d.WeightTonnes, 0) {
		errs = append(errs, fmt.Sprintf("weight_tonnes must be positive, got %v", d.WeightTonnes))
	}
	if strings.TrimSpace(d.OriginCountry) == "" {
		errs = append(errs, "origin_country is required")
	}
	if strings.TrimSpace(d.Importer) == "" {
		errs = append(errs, "importer is required")
	}
	if d.MeasuredIntensity != nil {
		if *d.MeasuredIntensity < 0 {
			errs = append(errs, fmt.Sprintf("measured_intensity must be non-negative, got %v", *d.MeasuredIntensity))
		}
	}
	if d.PaidCarbonAmount != nil {
		if *d.PaidCarbonAmount < 0 {
			errs = append(errs, fmt.Sprintf("paid_carbon_amount must be non-negative, got %v", *d.PaidCarbonAmount))
		}
		if d.PaidCarbonCurrency == nil || strings.TrimSpace(*d.PaidCarbonCurrency) == "" {
			if strict {
				errs = append(errs, "paid_carbon_currency is required when paid_carbon_amount is provided")
			}
		}
	}
	if strings.TrimSpace(d.DeclarationDate) == "" {
		errs = append(errs, "declaration_date is required")
	} else {
		t, err := parseDate(d.DeclarationDate)
		if err != nil {
			errs = append(errs, fmt.Sprintf("declaration_date invalid: %v", err))
		} else {
			d.parsedDate = &t
		}
	}
	return errs
}

func (d *Declaration) Quarter() (config.Quarter, error) {
	if d.parsedDate == nil {
		t, err := parseDate(d.DeclarationDate)
		if err != nil {
			return "", err
		}
		d.parsedDate = &t
	}
	switch {
	case d.parsedDate.Month() <= 3:
		return config.Q1, nil
	case d.parsedDate.Month() <= 6:
		return config.Q2, nil
	case d.parsedDate.Month() <= 9:
		return config.Q3, nil
	default:
		return config.Q4, nil
	}
}

func (d *Declaration) ParsedDate() (*time.Time, error) {
	if d.parsedDate == nil {
		t, err := parseDate(d.DeclarationDate)
		if err != nil {
			return nil, err
		}
		d.parsedDate = &t
	}
	return d.parsedDate, nil
}

func parseDate(s string) (time.Time, error) {
	layouts := []string{"2006-01-02", "2006/01/02", "01/02/2006", "20060102"}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date format: %s", s)
}

func LoadFromFile(path string, strict bool) (*ParseResult, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv":
		return loadCSV(path, strict)
	case ".json":
		return loadJSON(path, strict)
	default:
		return nil, fmt.Errorf("unsupported file extension %s, use .csv or .json", ext)
	}
}

func loadJSON(path string, strict bool) (*ParseResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read declaration file: %w", err)
	}
	var result ParseResult
	if err := json.Unmarshal(data, &result.Declarations); err != nil {
		return nil, fmt.Errorf("parse declaration json: %w", err)
	}
	validateAll(&result, strict)
	return &result, nil
}

func loadCSV(path string, strict bool) (*ParseResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open declaration file: %w", err)
	}
	defer f.Close()

	reader := csv.NewReader(f)
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read csv header: %w", err)
	}
	idx := buildHeaderIndex(header)

	var result ParseResult
	lineNum := 1
	for {
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv line %d: %w", lineNum+1, err)
		}
		lineNum++

		decl, warns, err := parseCSVRow(rec, idx, lineNum)
		for _, w := range warns {
			result.Warnings = append(result.Warnings, w)
		}
		if err != nil {
			if strict {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			result.Warnings = append(result.Warnings, ParseWarning{
				BatchID: getField(rec, idx, "batch_id"),
				Message: fmt.Sprintf("line %d skipped: %v", lineNum, err),
			})
			continue
		}
		result.Declarations = append(result.Declarations, decl)
	}
	validateAll(&result, strict)
	return &result, nil
}

func buildHeaderIndex(header []string) map[string]int {
	idx := make(map[string]int)
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(h))
		key = strings.ReplaceAll(key, " ", "_")
		idx[key] = i
	}
	return idx
}

func getField(rec []string, idx map[string]int, name string) string {
	i, ok := idx[name]
	if !ok || i >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[i])
}

func parseFloatField(rec []string, idx map[string]int, name string) (*float64, error) {
	s := getField(rec, idx, name)
	if s == "" {
		return nil, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid number %q", name, s)
	}
	return &v, nil
}

func parseCSVRow(rec []string, idx map[string]int, lineNum int) (Declaration, []ParseWarning, error) {
	var warns []ParseWarning
	d := Declaration{
		BatchID:         getField(rec, idx, "batch_id"),
		HSCode:          getField(rec, idx, "hs_code"),
		OriginCountry:   getField(rec, idx, "origin_country"),
		Importer:        getField(rec, idx, "importer"),
		DeclarationDate: getField(rec, idx, "declaration_date"),
		Supplier:        getField(rec, idx, "supplier"),
	}

	weightStr := getField(rec, idx, "weight_tonnes")
	if weightStr == "" {
		return d, warns, fmt.Errorf("weight_tonnes is required")
	}
	w, err := strconv.ParseFloat(weightStr, 64)
	if err != nil {
		return d, warns, fmt.Errorf("weight_tonnes invalid: %w", err)
	}
	d.WeightTonnes = w

	mi, err := parseFloatField(rec, idx, "measured_intensity")
	if err != nil {
		return d, warns, err
	}
	d.MeasuredIntensity = mi

	pca, err := parseFloatField(rec, idx, "paid_carbon_amount")
	if err != nil {
		return d, warns, err
	}
	d.PaidCarbonAmount = pca

	currency := getField(rec, idx, "paid_carbon_currency")
	if currency != "" {
		d.PaidCarbonCurrency = &currency
	}
	if pca != nil && currency == "" {
		warns = append(warns, ParseWarning{
			BatchID: d.BatchID,
			Message: "paid_carbon_amount provided without paid_carbon_currency",
		})
	}

	return d, warns, nil
}

func validateAll(result *ParseResult, strict bool) {
	if strict {
		var valid []Declaration
		for i := range result.Declarations {
			errs := result.Declarations[i].Validate(true)
			if len(errs) > 0 {
				for _, e := range errs {
					result.Warnings = append(result.Warnings, ParseWarning{
						BatchID: result.Declarations[i].BatchID,
						Message: fmt.Sprintf("validation error: %s", e),
					})
				}
			} else {
				valid = append(valid, result.Declarations[i])
			}
		}
		result.Declarations = valid
	} else {
		for i := range result.Declarations {
			errs := result.Declarations[i].Validate(false)
			for _, e := range errs {
				result.Warnings = append(result.Warnings, ParseWarning{
					BatchID: result.Declarations[i].BatchID,
					Message: fmt.Sprintf("validation warning: %s", e),
				})
			}
		}
	}
}
