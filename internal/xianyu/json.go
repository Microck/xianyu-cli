package xianyu

import (
	"encoding/json"
	"strconv"
)

func quote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func parseFloat(s string) (float64, error) { return strconv.ParseFloat(s, 64) }
