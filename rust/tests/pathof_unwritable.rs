//! `path_of` refuses what it cannot write (WP-4a): a declared key name that is empty or holds a control character is a declaration error, found before any
//! element is read, and the smaller code wins whatever the order of the keys and of the cases; a field name that cannot be written is refused too, never
//! answered with an empty or root path. The Go peer is `TestADeclarationErrorIsFoundBeforeAnyElementAndTheSmallerCodeWins` and its two neighbours.

use cic_primitive_forms::{
    path_of, Case, Elements, Entry, Error, Node, Presence, ScalarType, Shape, ShapeType, Step,
    Value,
};

const A: [&str; 6] = [
    "value",
    "access",
    "modify",
    "inherit",
    "default_injection",
    "conformance",
];

fn shape(t: ShapeType) -> Shape {
    Shape {
        shape_type: t,
        presence: Presence::Optional,
        nullable: false,
        has_default: false,
        default: None,
    }
}

fn scalar() -> Shape {
    shape(ShapeType::Scalar(ScalarType::String))
}

fn decl_shape(cases: &[Vec<&str>]) -> Shape {
    let cs = cases
        .iter()
        .enumerate()
        .map(|(i, keys)| Case {
            name: ((b'a' + u8::try_from(i).unwrap()) as char).to_string(),
            fields: keys.iter().map(|k| ((*k).to_string(), scalar())).collect(),
            key: keys.iter().map(|k| (*k).to_string()).collect(),
        })
        .collect::<Vec<_>>();
    let list = shape(ShapeType::DeclaredList {
        min_items: None,
        elements: Elements {
            choice: cs.len() > 1,
            cases: cs,
        },
    });
    shape(ShapeType::Composite(vec![("tags".to_string(), list)]))
}

fn ask_tag(s: &Shape, rec: Node) -> Result<String, Error> {
    let doc = Node::new(Value::Map(vec![Entry {
        key: "tags".into(),
        key_pos: None,
        value: Node::new(Value::Seq(vec![rec])),
    }]));
    let a: Vec<String> = A.iter().map(|s| (*s).to_string()).collect();
    path_of(&doc, s, &a, &[Step::Field("tags".into()), Step::Index(0)])
}

fn code_of(e: &Error) -> &'static str {
    match e {
        Error::Contract(v) => v[0].code,
        other => panic!("want a contract error, got {other:?}"),
    }
}

#[test]
fn a_declaration_error_is_found_before_any_element_and_the_smaller_code_wins() {
    let (empty, ctl) = ("", "a\u{1}b");
    let cases: Vec<(&str, Vec<Vec<&str>>, &str)> = vec![
        ("control character", vec![vec![ctl]], "PATH_SYNTAX"),
        ("U+001F is a control", vec![vec!["a\u{1f}b"]], "PATH_SYNTAX"),
        ("DEL is a control", vec![vec!["a\u{7f}b"]], "PATH_SYNTAX"),
        ("empty", vec![vec![empty]], "PATH_EMPTY_NAME"),
        (
            "empty then control",
            vec![vec![empty, ctl]],
            "PATH_EMPTY_NAME",
        ),
        (
            "control then empty",
            vec![vec![ctl, empty]],
            "PATH_EMPTY_NAME",
        ),
        (
            "two cases, empty second",
            vec![vec![ctl], vec![empty]],
            "PATH_EMPTY_NAME",
        ),
        (
            "two cases, empty first",
            vec![vec![empty], vec![ctl]],
            "PATH_EMPTY_NAME",
        ),
        (
            "a bad case after a good one",
            vec![vec!["ok"], vec![ctl]],
            "PATH_SYNTAX",
        ),
        (
            "a bad case before a good one",
            vec![vec![ctl], vec!["ok"]],
            "PATH_SYNTAX",
        ),
    ];
    for (name, cs, want) in cases {
        // a record that holds none of the keys: the declaration error must win over PATH_KEY_MISSING and PATH_CASE_NONE
        let err = ask_tag(&decl_shape(&cs), Node::new(Value::Map(vec![]))).unwrap_err();
        assert_eq!(code_of(&err), want, "{name}");
    }
}

#[test]
fn names_that_can_be_written_are_not_a_declaration_error() {
    for name in ["ok", "a b", "a\u{7e}b", "é", "a.b", "a]b", "a\u{20}b"] {
        let rec = Node::new(Value::Map(vec![Entry {
            key: name.into(),
            key_pos: None,
            value: Node::new(Value::Str("x".into())),
        }]));
        let p = ask_tag(&decl_shape(&[vec![name]]), rec)
            .unwrap_or_else(|e| panic!("name {name:?}: {e:?}"));
        assert!(!p.is_empty() && p != "$", "name {name:?}: {p:?}");
    }
}

#[test]
fn a_field_name_that_cannot_be_written_is_refused_not_an_empty_or_root_path() {
    let a: Vec<String> = A.iter().map(|s| (*s).to_string()).collect();
    for name in ["a\u{1}b", "a\u{7f}b", ""] {
        let s = shape(ShapeType::Composite(vec![(name.to_string(), scalar())]));
        let doc = Node::new(Value::Map(vec![Entry {
            key: name.into(),
            key_pos: None,
            value: Node::new(Value::Str("x".into())),
        }]));
        match path_of(&doc, &s, &a, &[Step::Field(name.into())]) {
            Err(Error::Unsupported(_)) => {}
            other => panic!("field {name:?}: want an Unsupported refusal, got {other:?}"),
        }
    }
    // the root itself is still "$"
    let root = shape(ShapeType::Composite(vec![]));
    assert_eq!(
        path_of(&Node::new(Value::Map(vec![])), &root, &a, &[]).unwrap(),
        "$"
    );
}
