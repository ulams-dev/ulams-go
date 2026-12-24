package auth

import "strings"

// UserSettingValue is the Go port of Ulams\Auth\Casts\UserSettingValueCast
// (api/packages/auth/src/Casts/UserSettingValueCast.php): the PHP model
// casts the user_settings value column through it, and the cast reads the
// values of the keys that start with "option_" as booleans — "1" and
// "true" are true, everything else false — while every other key keeps its
// stored string. The framework has no model casts, so the cast is a
// function the UserSetting read path calls; see
// port/packages/auth/deviations.md.
//
// The PHP cast also answers true for the integers 1 and the booleans true;
// those reach the cast only when code writes the attribute before the read,
// and the Go column is a string, so the string forms carry the same meaning.
func UserSettingValue(key string, value *string) any {
	if !strings.HasPrefix(key, "option_") {
		if value == nil {
			return nil
		}

		return *value
	}

	if value == nil {
		return false
	}

	switch *value {
	case "1", "true":
		return true
	default:
		return false
	}
}

// ValueAsBool applies UserSettingValue to the setting and answers its
// boolean reading, the way the PHP cast turns an option_ key's value into a
// bool. A setting whose key does not start with "option_" reads as false:
// the PHP cast answers the raw value for those keys and a caller that asks
// for a boolean only asks for option_ keys.
func (s UserSetting) ValueAsBool() bool {
	return UserSettingValue(s.Key, s.Value) == true
}
