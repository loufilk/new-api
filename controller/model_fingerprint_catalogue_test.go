package controller

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
)

func TestFingerprintCatalogueSortsUniqueModelsPerGroup(t *testing.T) {
	catalogue := fingerprintSettingsCatalogue{ModelsByGroup: map[string][]string{"empty": {}}}
	var abilities []model.AbilityWithChannel
	for _, item := range [][2]string{{"a", "z"}, {"a", "A"}, {"b", "z"}, {"a", "a"}, {"a", "z"}} {
		abilities = append(abilities, model.AbilityWithChannel{Ability: model.Ability{Group: item[0], Model: item[1]}})
	}
	catalogue.addModels(abilities)
	assert.Equal(t, map[string][]string{"empty": {}, "a": {"A", "a", "z"}, "b": {"z"}}, catalogue.ModelsByGroup)
}

func BenchmarkFingerprintCatalogue(b *testing.B) {
	for _, size := range []int{8, 512, 4096} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var abilities []model.AbilityWithChannel
			for i := range 4 * size {
				name := fmt.Sprintf("model-%05d", (i*17)%size)
				abilities = append(abilities, model.AbilityWithChannel{Ability: model.Ability{Group: "default", Model: name}})
			}
			b.ReportAllocs()
			for b.Loop() {
				catalogue := fingerprintSettingsCatalogue{ModelsByGroup: make(map[string][]string)}
				catalogue.addModels(abilities)
			}
		})
	}
}
