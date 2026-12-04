package brief

import "encoding/json/v2"

func jsonEncode(v any) ([]byte, error) { return json.Marshal(v) }
