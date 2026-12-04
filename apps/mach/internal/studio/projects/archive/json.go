package archive

import "encoding/json/v2"

func marshal(v any) ([]byte, error) { return json.Marshal(v, json.Deterministic(true)) }

func unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
