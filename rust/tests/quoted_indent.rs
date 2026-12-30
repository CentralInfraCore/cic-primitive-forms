//! A quoted scalar that goes on to a following line has to stay indented as the block that holds it asks (#188). The Go peer is
//! go/quoted_indent_test.go; this parser already answers so, the table pins it.

use cic_primitive_forms::{parse, Error};

#[test]
fn the_indentation_of_a_continued_quoted_scalar() {
    let refused = [
        "\u{feff}a: \"x\ny\"\n",
        "? k\n: \"x\ny\"\n",
        "p:\n  ? k\n  : \"x\n  y\"\n",
        "a: [{\"k\": }, \"x\ny\"]\n",
        "a: 1\nb: \"x\ny\"\n",
        "a: \"x\\\\\\\ny\"\n",
        "a: \"x\\\\\n\"\n",
        "a: \"x\\\n\n\"\n",
        "- -\n    [\"x\\\n\"]\n",
        "name: \"alph\ra\"\ncount: 3\n",
        "name: 'a\nlpha'\ncount: 3\n",
        "a: \"x\ny\"\n",
        "a: \"x\r\ny\"\n",
        "a: \"x\\\ny\"\n",
        "a: \"x\n\"\n",
        "a: \"x\n\ny\"\n",
        "p:\n  a: \"x\n  y\"\n",
        "p:\n  - \"x\n y\"\n",
        "- a: \"x\n  y\"\n",
        "- - \"x\n y\"\n",
        "a:\n  \"x\ny\"\n",
        "a: 1\n\"k\": \"x\ny\"\n",
        "a: [\"x\ny\"]\n",
        "a: {\"k\": \"x\ny\"}\n",
        "- [\"x\n\"]\n",
        "-\n  \"x\n\"\n",
        "a: \"x\ny\"\nb: 1\nb: 2\n",
        "a: 1\na: 2\nb: \"x\ny\"\n",
    ];
    let accepted = [
        "a: [\"x\\\n\"]\n",
        "\u{feff}a: \"x\n y\"\n",
        "? k\n: \"x\n y\"\n",
        "p:\n  ? k\n  : \"x\n   y\"\n",
        "a: 1\nb: \"x\n y\"\n",
        "a: [p, [\"x\ny\"]]\n",
        "a: [\"x\\\n\" ]\n",
        "a: \"x\\\\\\\n\"\n",
        "\"x\ny\"\n",
        "a: \"x\n y\"\n",
        "p:\n  a: \"x\n   y\"\n",
        "- \"x\ny\"\n",
        "p:\n  - \"x\n  y\"\n",
        "p:\n- \"x\ny\"\n",
        "a:\n    \"x\n y\"\n",
        "a: {b: \"x\ny\"}\n",
        "a: [b, \"x\ny\"]\n",
        "[\"x\ny\"]\n",
        "{a: \"x\ny\"}\n",
        "a: \"x\n\n y\"\n",
        "a:    'it''s\n that'\n",
        "a: {b: \"x\\\n\"}\n",
        "-\n  \"x\\\n\"\n",
        "a: \"x\\\r\n\"\n",
    ];
    for text in refused {
        assert!(
            matches!(parse(text), Err(Error::Syntax(_))),
            "{text:?}: {:?}",
            parse(text)
        );
    }
    for text in accepted {
        assert!(parse(text).is_ok(), "{text:?}: {:?}", parse(text));
    }
}
