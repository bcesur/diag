package session

import "regexp"

var (
	allowedPath     = regexp.MustCompile(`^(/version-info|/sovd/v1/components(/[a-z0-9_]+/(faults|data(/[a-z0-9_]+)?))?)$`)
	allowedDataItem = regexp.MustCompile(`^/sovd/v1/components/[a-z0-9_]+/data/[a-z0-9_]+$`)
)

// Allowed reports whether a technician may send method path to a car: only GET on /version-info and the car's four read routes.
func Allowed(method, path string) bool {
	return method == "GET" && allowedPath.MatchString(path)
}

// AllowedDataItem reports whether path is a read-only SOVD data item eligible for live streaming.
func AllowedDataItem(path string) bool {
	return allowedDataItem.MatchString(path)
}
