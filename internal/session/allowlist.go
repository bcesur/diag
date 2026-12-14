package session

import "regexp"

var allowedPath = regexp.MustCompile(`^/sovd/v1/components(/[a-z0-9_]+/(faults|data(/[a-z0-9_]+)?))?$`)

// Allowed reports whether a technician may send method path to a car: only GET on the car's four read routes.
func Allowed(method, path string) bool {
	return method == "GET" && allowedPath.MatchString(path)
}
