package common

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

var topupGroupRatio = map[string]float64{
	"default": 1,
	"vip":     1,
	"svip":    1,
}
var topupGroupRatioMutex sync.RWMutex

func TopupGroupRatio2JSONString() string {
	topupGroupRatioMutex.RLock()
	defer topupGroupRatioMutex.RUnlock()
	jsonBytes, err := json.Marshal(topupGroupRatio)
	if err != nil {
		SysError(LogText("error marshalling topup group ratio: %s", err.Error()))
	}
	return string(jsonBytes)
}

// ParseTopupGroupRatio also accepts a legacy blank optional setting. It means
// no overrides, not a request to copy the current defaults into the database.
func ParseTopupGroupRatio(raw string) (map[string]float64, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]float64{}, nil
	}
	var decoded map[string]*float64
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil || decoded == nil {
		return nil, errors.New("top-up group ratios must be a JSON object of non-negative numbers")
	}
	next := make(map[string]float64, len(decoded))
	for key, ratio := range decoded {
		if ratio == nil || *ratio < 0 {
			return nil, errors.New("top-up group ratios must be non-negative numbers")
		}
		next[key] = *ratio
	}
	return next, nil
}

func UpdateTopupGroupRatioByJSONString(jsonStr string) error {
	next, err := ParseTopupGroupRatio(jsonStr)
	if err != nil {
		return err
	}
	topupGroupRatioMutex.Lock()
	topupGroupRatio = next
	topupGroupRatioMutex.Unlock()
	return nil
}

func GetTopupGroupRatio(name string) float64 {
	topupGroupRatioMutex.RLock()
	defer topupGroupRatioMutex.RUnlock()
	ratio, ok := topupGroupRatio[name]
	if !ok {
		SysError(LogText("topup group ratio not found: %s", name))
		return 1
	}
	return ratio
}
