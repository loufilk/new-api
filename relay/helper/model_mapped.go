package helper

import (
	"errors"
	"fmt"
	"slices"

	rootcommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	"github.com/gin-gonic/gin"
)

// RecordErrorModel binds identifiers selected by the current attempt. Even
// without a mapping, an adaptor may choose a different deployment name.
// Keep earlier forms for diagnostic redaction, not routing or billing.
// Never infer a model from the request body, headers or a URL.
func RecordErrorModel(c *gin.Context, info *relaycommon.RelayInfo, model string) {
	if c == nil || !info.HasChannelMeta() || model == "" {
		return
	}
	if !info.IsModelMapped && model == info.OriginModelName {
		return
	}
	current := rootcommon.GetContextKeyString(c, constant.ContextKeyErrorUpstreamModel)
	if current == model {
		return
	}
	if current != "" {
		previous := c.GetStringSlice(string(constant.ContextKeyErrorModelVariants))
		if !slices.Contains(previous, current) {
			// The context can be copied by a stream reader. Never mutate a published slice.
			rootcommon.SetContextKey(c, constant.ContextKeyErrorModelVariants, append(slices.Clone(previous), current))
		}
	}
	rootcommon.SetContextKey(c, constant.ContextKeyErrorUpstreamModel, model)
}

func ModelMappedHelper(c *gin.Context, info *relaycommon.RelayInfo, request dto.Request) error {
	if info.ChannelMeta == nil {
		info.ChannelMeta = &relaycommon.ChannelMeta{}
	}

	rootcommon.SetContextKey(c, constant.ContextKeyErrorUpstreamModel, "")
	rootcommon.SetContextKey(c, constant.ContextKeyErrorModelVariants, []string(nil))
	// map model name
	modelMapping := c.GetString("model_mapping")
	if modelMapping != "" && modelMapping != "{}" {
		modelMap := make(map[string]string)
		err := rootcommon.Unmarshal([]byte(modelMapping), &modelMap)
		if err != nil {
			return fmt.Errorf("unmarshal_model_mapping_failed")
		}

		// 支持链式模型重定向，最终使用链尾的模型
		currentModel := info.OriginModelName
		visitedModels := map[string]bool{
			currentModel: true,
		}
		for {
			mappedModel, exists := modelMap[currentModel]
			baseModel := hostreasoning.BaseModelName(currentModel)
			if (!exists || mappedModel == "") && baseModel != currentModel {
				mappedModel, exists = modelMap[baseModel]
			}
			if exists && mappedModel != "" {
				// 模型重定向循环检测，避免无限循环
				if visitedModels[mappedModel] {
					if mappedModel == currentModel {
						if currentModel == info.OriginModelName {
							info.IsModelMapped = false
							return nil
						}

						info.IsModelMapped = true
						break
					}
					return errors.New("model_mapping_contains_cycle")
				}
				visitedModels[mappedModel] = true
				currentModel = mappedModel
				info.IsModelMapped = true
			} else {
				break
			}
		}
		if info.IsModelMapped {
			info.UpstreamModelName = currentModel
			rootcommon.SetContextKey(c, constant.ContextKeyErrorUpstreamModel, currentModel)
		}
	}

	if request != nil {
		request.SetModelName(info.UpstreamModelName)
	}
	return nil
}
