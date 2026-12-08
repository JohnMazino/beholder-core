// SPDX-License-Identifier: MIT

package naming

import "strings"

// MDNSHost returns the stable mDNS name for a server, e.g.
// "srv_ab12cd34" -> "beholder-ab12cd34.local".
func MDNSHost(serverID string) string {
	id := strings.TrimPrefix(serverID, "srv_")
	id = strings.ToLower(id)
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	label := strings.Trim(b.String(), "-")
	if label == "" {
		label = "server"
	}
	return "beholder-" + label + ".local"
}
