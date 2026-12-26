package members

import "strings"

// blockedWords can't appear in a username: insults, and words that pose as
// the club. Whole words only, so real names like Dickson and Kwashitey pass.
var blockedWords = wordSet(`
	1mc admin administrator moderator official onemillionclub reviewer staff support
	arse arsehole ass asshole bastard bitch bollocks bullshit cock cunt dick dickhead
	fag faggot fuck fucker fucking fucked motherfucker nigga nigger paedo pedo penis porn
	prostitute pussy rape rapist retard shit shitty slut twat vagina wank wanker whore
	aboa gyimii kwasea kwasia nazi hitler
`)

var lookalikes = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t")

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// blockedUsername checks each word, then the whole name with the gaps
// closed ("f u c k"), both as typed and with digits read as letters.
func blockedUsername(name string) bool {
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == ' ' || r == '-' })
	for _, w := range append(words, strings.Join(words, "")) {
		letters := strings.TrimRight(w, "0123456789")
		if blockedWords[w] || blockedWords[letters] || blockedWords[lookalikes.Replace(w)] {
			return true
		}
	}
	return false
}
