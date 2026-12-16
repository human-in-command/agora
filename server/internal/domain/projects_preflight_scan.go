package domain

import (
	"fmt"
	"strings"
)

// Per-family anti-leak scans of one showable text field, sharing a deduplicated
// issue sink.

// scanAgentHandles flags agent addresses (name@machine).
func scanAgentHandles(text string, scan preflightScan) {
	for _, loc := range agentHandleRe.FindAllStringIndex(text, -1) {
		if (loc[0] == 0 || !isIdentDotDash(text[loc[0]-1])) && (loc[1] == len(text) || !isIdentDotDash(text[loc[1]])) {
			matched := text[loc[0]:loc[1]]
			scan.add("agent_handle", matched,
				fmt.Sprintf("names agent address `%s`", matched),
				fmt.Sprintf("Do not name `%s`: describe the responsibility in plain words and put the target repository in internal `references`.", matched))
		}
	}
}

// scanOtherRepositories flags the other repositories' display names.
func scanOtherRepositories(text string, otherNames []string, scan preflightScan) {
	for _, other := range otherNames {
		if matched, ok := findBounded(text, other, true, isIdentSlashDash); ok {
			scan.add("other_repository", matched,
				fmt.Sprintf("names another repository `%s`", matched),
				fmt.Sprintf("Remove `%s` from showable text and link it via internal `references`.", matched))
		}
	}
}

// scanRepositoryKeysAndHosts flags repository keys and forge hosts.
func scanRepositoryKeysAndHosts(text string, keys, hosts []string, scan preflightScan) {
	lowerText := strings.ToLower(text)
	for _, key := range keys {
		if strings.Contains(lowerText, key) {
			scan.add("repository_key", key,
				fmt.Sprintf("contains repository key `%s`", key),
				"Remove repository remote keys from showable text.")
		}
	}
	for _, host := range hosts {
		if matched, ok := findBounded(text, host, true, isIdentDotDash); ok {
			scan.add("forge_host", matched,
				fmt.Sprintf("names forge host `%s`", matched),
				"Write 'the forge' or 'the local forge' instead of naming the forge host.")
		}
	}
}

// scanMachineNames flags machine names (case-sensitive, after stripping the
// owner's own repository name).
func scanMachineNames(text string, machineTokens []string, ownDisplayName string, scan preflightScan) {
	stripped := stripOwnNames(text, ownDisplayName)
	for _, tok := range machineTokens {
		if matched, ok := findBounded(stripped, tok, false, isASCIIWord); ok {
			scan.add("machine_name", matched,
				fmt.Sprintf("names machine `%s`", matched),
				"Write 'the server' or 'the workstation' instead of naming a specific machine.")
		}
	}
}

// scanAddressesAndPorts flags IPv4 addresses, localhost and port mentions.
func scanAddressesAndPorts(text string, scan preflightScan) {
	for _, loc := range ipv4Re.FindAllStringIndex(text, -1) {
		prevOK := loc[0] == 0 || (text[loc[0]-1] != '.' && (text[loc[0]-1] < '0' || text[loc[0]-1] > '9'))
		nextOK := loc[1] == len(text) || (text[loc[1]] != '.' && (text[loc[1]] < '0' || text[loc[1]] > '9'))
		if prevOK && nextOK {
			matched := text[loc[0]:loc[1]]
			if isValidIPv4(matched) {
				scan.add("ip_address", matched,
					fmt.Sprintf("contains IP address `%s`", matched),
					"Remove IP addresses from the showable sheet; host details belong in presence.")
			}
		}
	}
	for _, matched := range localhostRe.FindAllString(text, -1) {
		scan.add("ip_address", matched,
			fmt.Sprintf("contains `%s`", matched),
			"Remove `localhost` from the showable sheet.")
	}
	scanPortMentions(text, scan)
}

// scanPortMentions flags port numbers, both worded and colon forms, skipping
// HH:MM times and scheme-like prefixes.
func scanPortMentions(text string, scan preflightScan) {
	for _, matched := range wordPortRe.FindAllString(text, -1) {
		scan.add("port", matched,
			fmt.Sprintf("mentions port `%s`", matched),
			"Remove port numbers from the showable sheet; network details stay on the machine.")
	}
	for _, loc := range colonPortRe.FindAllStringSubmatchIndex(text, -1) {
		start := loc[0]
		portStr := text[loc[2]:loc[3]]
		if !isValidPort(portStr) {
			continue
		}
		// Avoid flagging HH:MM times (two digits preceded by a digit).
		if start >= 1 && text[start-1] >= '0' && text[start-1] <= '9' && len(portStr) == 2 {
			continue
		}
		// Avoid matching letters immediately before colon (like scheme:1234).
		if start >= 1 && ((text[start-1] >= 'a' && text[start-1] <= 'z') || (text[start-1] >= 'A' && text[start-1] <= 'Z')) {
			continue
		}
		matched := text[loc[0]:loc[1]]
		scan.add("port", matched,
			fmt.Sprintf("mentions port `%s`", matched),
			"Remove port numbers from the showable sheet.")
	}
}

// scanPathsAndDomains flags filesystem paths, URLs and domains.
func scanPathsAndDomains(text string, scan preflightScan) {
	for _, loc := range tildePathRe.FindAllStringIndex(text, -1) {
		if loc[0] == 0 || !isIdentDotDash(text[loc[0]-1]) {
			matched := text[loc[0]:loc[1]]
			scan.add("path", matched,
				fmt.Sprintf("contains filesystem path `%s`", matched),
				"Remove local filesystem paths from the showable sheet; paths belong in presence.")
		}
	}
	for _, loc := range absUnixPathRe.FindAllStringIndex(text, -1) {
		prevOK := loc[0] == 0 || (!isIdentDotDash(text[loc[0]-1]) && text[loc[0]-1] != ':' && text[loc[0]-1] != '/')
		if prevOK {
			matched := text[loc[0]:loc[1]]
			scan.add("path", matched,
				fmt.Sprintf("contains filesystem path `%s`", matched),
				"Remove local filesystem paths from the showable sheet; paths belong in presence.")
		}
	}
	for _, loc := range winPathRe.FindAllStringIndex(text, -1) {
		if loc[0] == 0 || !isASCIIWord(text[loc[0]-1]) {
			matched := text[loc[0]:loc[1]]
			scan.add("path", matched,
				fmt.Sprintf("contains filesystem path `%s`", matched),
				"Remove local filesystem paths from the showable sheet; paths belong in presence.")
		}
	}
	for _, matched := range urlRe.FindAllString(text, -1) {
		scan.add("domain", matched,
			fmt.Sprintf("contains URL `%s`", matched),
			"Remove URLs and domains from the showable sheet.")
	}
	for _, loc := range domainRe.FindAllStringIndex(text, -1) {
		prevOK := loc[0] == 0 || (!isASCIIWord(text[loc[0]-1]) && text[loc[0]-1] != '@' && text[loc[0]-1] != '/' && text[loc[0]-1] != '-')
		nextOK := loc[1] == len(text) || !isIdentDotDash(text[loc[1]])
		if prevOK && nextOK {
			matched := text[loc[0]:loc[1]]
			scan.add("domain", matched,
				fmt.Sprintf("contains domain `%s`", matched),
				"Remove domains from the showable sheet.")
		}
	}
}
