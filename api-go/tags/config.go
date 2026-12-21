package tags

import (
	"encoding/json"
	"os"
)

// tagModelMapEnv is the environment variable the Go port reads the
// ulams_tags.tag_model_map configuration from. It holds a JSON object
// mapping the model_type the API sends to the value PHP's
// ulams_tags.tag_model_map would hold for it — a class name or a morph
// alias (TagDto::setModelName reads
// config("ulams_tags.tag_model_map.{model_type}", null)). The PHP default
// is an empty map (api/packages/tags/src/config.php); the Go default is
// the same. The settings package port will layer its database values over
// this later; see port/packages/tags/deviations.md.
const tagModelMapEnv = "ULAMS_TAGS_TAG_MODEL_MAP"

// tagModelMap reads the tag model map from the environment. It reads on
// every call so tests can set the variable with t.Setenv. Invalid JSON
// answers the empty map, the PHP default: the insert then answers its
// unknown-model-type error instead of a configuration error.
func tagModelMap() map[string]string {
	raw := os.Getenv(tagModelMapEnv)
	if raw == "" {
		return nil
	}

	var mapping map[string]string
	if err := json.Unmarshal([]byte(raw), &mapping); err != nil {
		return nil
	}

	return mapping
}
