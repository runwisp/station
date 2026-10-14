package httpx

import "strings"

// ErrDetail is what err adds after sentinel when it was built as
// fmt.Errorf("%w: detail", sentinel): the field, value or permission a
// handler appends to its own sentence. "" when err carries nothing extra.
func ErrDetail(err, sentinel error) string {
	msg, prefix := err.Error(), sentinel.Error()+": "
	if i := strings.Index(msg, prefix); i >= 0 {
		return msg[i+len(prefix):]
	}
	return ""
}
