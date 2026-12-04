package forms

import (
	"strconv"
	"strings"
)

// The PoC numeric profile cic-poc-numeric/1 (Engine fixtures/numeric-profile/vectors.json is its normative corpus; testdata/p5/numeric-profile-vectors.json
// is a pinned copy). A number is accepted if and only if its ORIGINAL token is written 0 or -?[1-9][0-9]* and its magnitude is at most 2^53-1: the
// check is on the token text, before any conversion to a number, so a decimal or exponent writing of an integral value, a sign, a leading zero and a
// value that a float64 or an int64 would round or wrap are all refused as written.
//
// The profile is a restriction of the PoC, not of the Forms: Parse and ParseWith keep the general model (decimal integers that fit int64), and only
// ParsePoC applies the profile.
const (
	// NumericProfilePoC is the name of the profile.
	NumericProfilePoC = "cic-poc-numeric/1"
	// NumericProfileLimit is the largest magnitude of an accepted integer, 2^53-1.
	NumericProfileLimit = 1<<53 - 1
	// NumericProfileCode is the code of a refusal under the profile. It is outside the registry of corpus/codes.yaml, as the codes of ErrUnsupported,
	// ErrSyntax and ErrLimit are: the profile is an admission boundary of the PoC, not a contract response of ADR 0007.
	NumericProfileCode = "E_NUMERIC_PROFILE"
)

// NumericProfileToken reports whether the number token t is within the profile: 0, or an optional minus sign, a digit 1 to 9 and more digits, with a
// magnitude of at most NumericProfileLimit. Nothing else is: not -0, not a plus sign, not a leading zero, not a decimal point or an exponent.
func NumericProfileToken(t string) bool {
	if t == "0" {
		return true
	}
	digits := strings.TrimPrefix(t, "-")
	// the first digit is 1 to 9: no leading zero (and not the empty text of "" or "-")
	if digits == "" || digits[0] < '1' {
		return false
	}
	// ParseUint in base 10 accepts digits only (no sign, no underscore, no space), and with 53 bits it accepts exactly the magnitudes up to 2^53-1,
	// NumericProfileLimit: it is the check that every character is a digit and the range check in one
	_, err := strconv.ParseUint(digits, 10, 53)
	return err == nil
}

// looksNumeric reports whether the plain scalar s is spelled like a number the general model reads or refuses as a number: a decimal integer, a float
// or a hexadecimal or octal spelling.
func looksNumeric(s string) bool {
	return decimalRe.MatchString(s) || floatRe.MatchString(s) || radixRe.MatchString(s)
}

// profileError is the refusal of a token under the profile.
func profileError(token string, at *Pos) *Error {
	where := ""
	if at != nil {
		where = " at line " + strconv.Itoa(at.Line) + ", column " + strconv.Itoa(at.Column)
	}
	return &Error{Kind: ErrProfile, Detail: "the number " + strconv.Quote(token) + where + " is outside " + NumericProfilePoC}
}

// ParsePoC reads one YAML document as Parse does, and refuses under the PoC numeric profile every plain number written in a way the profile does
// not accept. The check is on the scalar's own text, before it is converted. A quoted scalar is a string, and a mapping key is its text: neither is
// a number. The error is an *Error of kind ErrProfile for a refused number, and the error of Parse otherwise.
func ParsePoC(text string) (*Node, error) {
	return parseWith(text, DefaultLimits(), true)
}

// CheckNumericProfile checks a document that was not read by ParsePoC (a node built from another source) against the profile, by its values: an
// integer outside plus or minus NumericProfileLimit and a number the model does not carry (KindUnsupported: a float, or an integer beyond int64) are
// refused. The original token is gone by then, so this cannot see -0 or a plus sign: ParsePoC is the check on the token. The error is an *Error of
// kind ErrProfile, or nil.
func CheckNumericProfile(n *Node) error {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case KindInt:
		if n.Int > NumericProfileLimit || n.Int < -NumericProfileLimit {
			return profileError(strconv.FormatInt(n.Int, 10), n.Pos)
		}
	case KindUnsupported:
		return profileError(n.Str, n.Pos)
	case KindSeq:
		for _, it := range n.Items {
			if err := CheckNumericProfile(it); err != nil {
				return err
			}
		}
	case KindMap:
		for _, e := range n.Entries {
			if err := CheckNumericProfile(e.Value); err != nil {
				return err
			}
		}
	}
	return nil
}
