package utils

type unsetType struct{}

// Unset is a sentinel value skipped during RecursiveMerge.
var Unset = unsetType{}

// IsUnset reports whether v is the Unset sentinel.
func IsUnset(v any) bool {
	_, ok := v.(unsetType)
	return ok
}

// RecursiveMerge merges multiple maps recursively. Later maps take precedence.
func RecursiveMerge(dicts ...map[string]any) map[string]any {
	result := make(map[string]any)
	for _, d := range dicts {
		if d == nil {
			continue
		}
		for k, v := range d {
			if IsUnset(v) {
				continue
			}
			vMap, vIsMap := v.(map[string]any)
			existing, exists := result[k]
			existingMap, existingIsMap := existing.(map[string]any)
			if exists && existingIsMap && vIsMap {
				result[k] = RecursiveMerge(existingMap, vMap)
			} else if vIsMap {
				result[k] = RecursiveMerge(vMap)
			} else {
				result[k] = v
			}
		}
	}
	return result
}

func DeepCopyMap(m map[string]any) map[string]any {
	return RecursiveMerge(m)
}
