package recipients

// ContactPreference is the channel a recipient would rather be messaged on;
// the zero value means no preference (NULL in recipients.contact_preference).
// It only matters for a batch sent "according to preferences"; any other batch
// uses the channels the sender chose for everyone.
type ContactPreference = Channel

// NoPreference is the zero ContactPreference.
const NoPreference ContactPreference = ""

// ValidPreference reports whether p is empty, e-mail or SMS.
func ValidPreference(p ContactPreference) bool {
	return p == NoPreference || p == ChannelEmail || p == ChannelSMS
}

// TargetChannels returns the channels a message is meant to go to for one
// recipient, in the order e-mail, SMS, before checking which of them work.
//
//   - Without respectPreferences everyone gets fallback, the sender's choice.
//   - With it, a recipient who prefers a channel gets only that one. When the
//     preferred channel cannot be used but the other can, the other one is the
//     way the message still reaches them. A recipient without a preference gets
//     fallback, the backup route chosen in the composer.
//
// canEmail and canSMS say which channels work for the recipient. An empty
// fallback means both channels.
func TargetChannels(pref ContactPreference, canEmail, canSMS bool, fallback []Channel, respectPreferences bool) []Channel {
	if len(fallback) == 0 {
		fallback = []Channel{ChannelEmail, ChannelSMS}
	}
	if !respectPreferences || pref == NoPreference {
		return ordered(fallback)
	}
	works := map[Channel]bool{ChannelEmail: canEmail, ChannelSMS: canSMS}
	if works[pref] {
		return []Channel{pref}
	}
	other := ChannelSMS
	if pref == ChannelSMS {
		other = ChannelEmail
	}
	if works[other] {
		return []Channel{other}
	}
	// Neither works: the preferred channel stays the target, so the person shows
	// up as unreachable rather than silently disappearing.
	return []Channel{pref}
}

func ordered(in []Channel) []Channel {
	var out []Channel
	for _, c := range []Channel{ChannelEmail, ChannelSMS} {
		for _, x := range in {
			if x == c {
				out = append(out, c)
				break
			}
		}
	}
	return out
}
