package geo

import (
	"fmt"

	"github.com/uber/h3-go/v4"
)

const DefaultResolution = 9

func ValidateCell9(value string) (h3.Cell, error) {
	cell := h3.CellFromString(value)
	if !cell.IsValid() || cell.Resolution() != DefaultResolution {
		return 0, fmt.Errorf("invalid h3 res 9 cell: %q", value)
	}
	return cell, nil
}

func Center(value string) (lat, lng float64, err error) {
	cell, err := ValidateCell9(value)
	if err != nil {
		return 0, 0, err
	}
	ll, err := cell.LatLng()
	if err != nil {
		return 0, 0, err
	}
	return ll.Lat, ll.Lng, nil
}

func ToInt64(value string) (int64, error) {
	cell, err := ValidateCell9(value)
	if err != nil {
		return 0, err
	}
	return int64(cell), nil
}

func FromInt64(value int64) string {
	return h3.Cell(value).String()
}
