//! The PoC numeric profile `cic-poc-numeric/1` (Engine `fixtures/numeric-profile/vectors.json` is its normative corpus; `testdata/p5/numeric-profile-vectors.json`
//! is a pinned copy). A number is accepted if and only if its ORIGINAL token is written `0` or `-?[1-9][0-9]*` and its magnitude is at most 2^53-1: the
//! check is on the token text, before any conversion to a number, so a decimal or exponent writing of an integral value, a sign, a leading zero and a value
//! that a float64 or an i64 would round or wrap are all refused as written.
//!
//! The profile is a restriction of the PoC, not of the Forms: `parse` and `parse_with` keep the general model (decimal integers that fit i64), and only
//! [`parse_poc`](crate::parse_poc) applies the profile.

use crate::node::{Node, Value};

/// The name of the profile.
pub const NUMERIC_PROFILE_POC: &str = "cic-poc-numeric/1";
/// The largest magnitude of an accepted integer, 2^53-1.
pub const NUMERIC_PROFILE_LIMIT: i64 = (1 << 53) - 1;
/// The code of a refusal under the profile. It is outside the registry of `corpus/codes.yaml`, as the codes of `Error::Unsupported`, `Error::Syntax`
/// and `Error::Limit` are: the profile is an admission boundary of the PoC, not a contract response of ADR 0007.
pub const NUMERIC_PROFILE_CODE: &str = "E_NUMERIC_PROFILE";

/// Whether the number token `t` is within the profile: `0`, or an optional minus sign, a digit 1 to 9 and more digits, with a magnitude of at most
/// [`NUMERIC_PROFILE_LIMIT`]. Nothing else is: not `-0`, not a plus sign, not a leading zero, not a decimal point or an exponent.
#[must_use]
pub fn numeric_profile_token(t: &str) -> bool {
    if t == "0" {
        return true;
    }
    let digits = t.strip_prefix('-').unwrap_or(t);
    if !digits.starts_with(|c: char| ('1'..='9').contains(&c))
        || !digits.bytes().all(|b| b.is_ascii_digit())
    {
        return false;
    }
    // 2^53-1 has 16 digits: a longer run is out of range, and the parse below can no longer overflow
    digits.len() <= 16
        && digits
            .parse::<u64>()
            .is_ok_and(|v| v <= NUMERIC_PROFILE_LIMIT.unsigned_abs())
}

/// The refusal of a token under the profile.
pub(crate) fn profile_error(token: &str) -> crate::Error {
    crate::Error::Profile(format!(
        "the number {token:?} is outside {NUMERIC_PROFILE_POC}"
    ))
}

/// Checks a document that was not read by [`parse_poc`](crate::parse_poc) (a node built from another source) against the profile, by its values: an
/// integer outside plus or minus [`NUMERIC_PROFILE_LIMIT`] and a number the model does not carry ([`Value::Unsupported`]: a float, or an integer beyond
/// i64) are refused. The original token is gone by then, so this cannot see `-0` or a plus sign: `parse_poc` is the check on the token.
///
/// # Errors
/// [`Error::Profile`](crate::Error::Profile) for the first refused number.
pub fn check_numeric_profile(n: &Node) -> Result<(), crate::Error> {
    match &n.value {
        Value::Int(i) if i.unsigned_abs() > NUMERIC_PROFILE_LIMIT.unsigned_abs() => {
            Err(profile_error(&i.to_string()))
        }
        Value::Unsupported(s) => Err(profile_error(s)),
        Value::Seq(items) => items.iter().try_for_each(check_numeric_profile),
        Value::Map(entries) => entries
            .iter()
            .try_for_each(|e| check_numeric_profile(&e.value)),
        _ => Ok(()),
    }
}
