package layout

import "strings"

// noLineStart holds the characters a line may not start with: closing
// brackets and punctuation, small kana, the prolonged sound mark and the
// iteration marks (UAX #14 classes CL, CP, EX, IS, NS and CJ), as QtWebKit
// keeps them with the character before.
const noLineStart = "、。，．・：；？！）」』】〕〉》｝］〙〗〟’”ー々〻ゝゞヽヾ" +
	"ぁぃぅぇぉっゃゅょゎゕゖァィゥェォッャュョヮヵヶㇰㇱㇲㇳㇴㇵㇶㇷㇸㇹㇺㇻㇼㇽㇾㇿ" +
	"‐゠–〜～･｡｣､ｧｨｩｪｫｬｭｮｯｰ),.:;!?]}%"

// noLineEnd holds the characters a line may not end with: opening brackets
// and quotes (UAX #14 class OP).
const noLineEnd = "（「『【〔〈《｛［〘〖〝‘“｢([{"

// breakBetween reports whether a line may break between prev and r as far
// as their punctuation goes.
func breakBetween(prev, r rune) bool {
	return !strings.ContainsRune(noLineStart, r) && (prev == 0 || !strings.ContainsRune(noLineEnd, prev))
}
