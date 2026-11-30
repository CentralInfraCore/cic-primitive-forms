//! The PoC numeric profile (`cic-poc-numeric/1`) on its normative corpus, `testdata/p5/numeric-profile-vectors.json` (a pinned copy of the Engine file named in
//! `numeric-profile-vectors.pin`): the ORIGINAL tokens, as text, each in every block-style wrapper. The Engine applies the same file to `profile_ok`; the Go
//! peer is `TestNumericProfileTokensInEveryWrapper`.

use cic_primitive_forms::{
    check_numeric_profile, numeric_profile_token, parse, parse_poc, Entry, Error, Node, Value,
    NUMERIC_PROFILE_CODE, NUMERIC_PROFILE_LIMIT,
};
use serde_json::Value as J;

fn corpus() -> J {
    let root = std::env::var_os("CIC_FORMS_ROOT").map_or_else(
        || std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
        std::path::PathBuf::from,
    );
    serde_json::from_str(
        &std::fs::read_to_string(root.join("testdata/p5/numeric-profile-vectors.json")).unwrap(),
    )
    .unwrap()
}

#[test]
fn every_token_in_every_wrapper() {
    let c = corpus();
    assert_eq!(c["contract"], "cic-poc-numeric/1");
    assert_eq!(c["limit"].as_i64(), Some(NUMERIC_PROFILE_LIMIT));
    let wrappers = c["wrappers_yaml"].as_array().unwrap();
    let tokens = c["tokens"].as_array().unwrap();
    assert!(
        wrappers.len() >= 4 && tokens.len() >= 30,
        "a thin corpus passes trivially"
    );
    for t in tokens {
        let (id, token) = (t["id"].as_str().unwrap(), t["token"].as_str().unwrap());
        let want = t["expect"] == "accept";
        assert_eq!(
            numeric_profile_token(token),
            want,
            "{id}: numeric_profile_token({token:?})"
        );
        for w in wrappers {
            let text = w.as_str().unwrap().replace("$T", token);
            match (parse_poc(&text), want) {
                (Ok(_), true) => {}
                (Ok(_), false) => panic!("{id}: {text:?} accepted, the profile refuses {token:?}"),
                (Err(e), true) => panic!("{id}: {text:?} refused: {e:?}"),
                (Err(Error::Profile(_)), false) => {}
                (Err(e), false) => panic!(
                    "{id}: {text:?} refused with {}, want {NUMERIC_PROFILE_CODE}",
                    e.code()
                ),
            }
        }
    }
}

#[test]
fn the_general_parse_is_not_narrowed_by_the_profile() {
    for input in [
        "n: 9007199254740992\n",
        "n: -9223372036854775808\n",
        "n: +1\n",
        "n: -0\n",
    ] {
        let n = parse(input)
            .unwrap_or_else(|e| panic!("parse({input:?}) = {e:?}: the general model changed"));
        let Value::Map(entries) = &n.value else {
            panic!("a mapping")
        };
        assert!(matches!(entries[0].value.value, Value::Int(_)), "{input:?}");
        assert!(
            parse_poc(input).is_err(),
            "parse_poc({input:?}) accepted a token the profile refuses"
        );
    }
}

#[test]
fn the_profile_only_checks_plain_numbers() {
    for input in [
        "s: \"9007199254740993\"\n",
        "s: '1.5'\n",
        "9007199254740993: x\n",
        "1.5: x\n",
        "s: v1.5\n",
        "s: 1e9x\n",
        "s: abc\n",
    ] {
        assert!(parse_poc(input).is_ok(), "parse_poc({input:?}) refused");
    }
}

#[test]
fn a_node_tree_is_checked_by_its_values() {
    let int = |i: i64| Node::new(Value::Int(i));
    let ok = Node::new(Value::Map(vec![Entry {
        key: "a".into(),
        key_pos: None,
        value: Node::new(Value::Seq(vec![
            int(NUMERIC_PROFILE_LIMIT),
            int(-NUMERIC_PROFILE_LIMIT),
            Node::new(Value::Str("1.5".into())),
        ])),
    }]));
    assert!(check_numeric_profile(&ok).is_ok());
    let nested = Node::new(Value::Map(vec![Entry {
        key: "a".into(),
        key_pos: None,
        value: Node::new(Value::Seq(vec![int(NUMERIC_PROFILE_LIMIT + 1)])),
    }]));
    for (name, bad) in [
        ("above", int(NUMERIC_PROFILE_LIMIT + 1)),
        ("below", int(-NUMERIC_PROFILE_LIMIT - 1)),
        ("i64 min", int(i64::MIN)),
        ("unsupported", Node::new(Value::Unsupported("1.5".into()))),
        ("nested", nested),
    ] {
        match check_numeric_profile(&bad) {
            Err(e) => assert_eq!(e.code(), NUMERIC_PROFILE_CODE, "{name}"),
            Ok(()) => panic!("{name}: accepted"),
        }
    }
}
