// Package sevenziptest locates a 7-Zip, with which tests build archives.
package sevenziptest

import "os/exec"

// Find returns the path of 7-Zip, or "" if it is not installed.
func Find() string {
	for _, name := range []string{"7zz", "7z"} {
		if tool, err := exec.LookPath(name); err == nil {
			return tool
		}
	}
	return ""
}
