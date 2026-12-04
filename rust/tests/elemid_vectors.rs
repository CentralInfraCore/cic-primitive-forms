//! The shared element-identity vectors of the Engine (`cic-elemid/1`, `testdata/p5/elemid-vectors.json`, copied from the Engine commit named in
//! `testdata/p5/elemid-vectors.pin`) applied to the Forms element identity (`path_of`, ADR 0006). Every vector is run under every permutation
//! of its elements. The Go peer is `TestSharedElementIdentityVectors`.
//!
//! A vector either agrees, or it is listed in `KNOWN_DIVERGENCE` with the reason; the test fails on an unlisted divergence AND on a listed
//! one that now agrees, so the list can neither hide a new break nor go stale.

use cic_primitive_forms::{
    check_numeric_profile, path_of, Case, Elements, Entry, Error, Node, Presence, ScalarType,
    Shape, ShapeType, Step, Value,
};
use serde_json::Value as J;

/// Vector id -> why the Forms outcome differs from the Engine's. The same list as the Go peer.
const KNOWN_DIVERGENCE: &[(&str, &str)] = &[
    ("N07", "the Forms parse refuses a float (UNSUPPORTED_SYNTAX) before an identity is asked for; the Engine refuses with PATH_KEY_TYPE. Both refuse, the code differs"),
    ("N08", "as N07, for 100.5"),
    ("N13", "the Forms parse refuses an integer beyond int64 (UNSUPPORTED_SYNTAX); the Engine refuses with E_NUMERIC_PROFILE. Both refuse, the code differs"),
];

/// The order of the Engine's checks (docs/ELEMENT-IDENTITY.md): the lowest phase anywhere in the list decides the code.
fn phase(code: &str) -> u32 {
    match code {
        "PATH_EMPTY_NAME" | "PATH_SYNTAX" | "PATH_KEY_UNSUPPORTED" => 2,
        "UNSUPPORTED_SYNTAX" => 3,
        "PATH_KEY_MISSING" => 4,
        "PATH_KEY_TYPE" => 5,
        "PATH_INTEGER_RANGE" | "E_NUMERIC_PROFILE" => 7,
        "PATH_DUPLICATE_IDENTITY" => 9,
        _ => 99,
    }
}

/// One JSON value as a document node; `None` for a number the document model does not carry (a float or an integer beyond i64), which the
/// Forms parse refuses before an identity is ever asked for.
fn node_of(v: &J) -> Option<Node> {
    Some(Node::new(match v {
        J::Null => Value::Null,
        J::Bool(b) => Value::Bool(*b),
        J::String(s) => Value::Str(s.clone()),
        J::Number(n) => Value::Int(n.as_i64().filter(|_| n.is_i64())?),
        J::Array(items) => Value::Seq(items.iter().map(node_of).collect::<Option<Vec<_>>>()?),
        J::Object(m) => {
            let mut keys: Vec<&String> = m.keys().collect();
            keys.sort();
            let mut entries = Vec::new();
            for k in keys {
                entries.push(Entry {
                    key: k.clone(),
                    key_pos: None,
                    value: node_of(&m[k])?,
                });
            }
            Value::Map(entries)
        }
    }))
}

fn scalar(t: ScalarType) -> Shape {
    Shape {
        shape_type: ShapeType::Scalar(t),
        presence: Presence::Optional,
        nullable: false,
        has_default: false,
        default: None,
    }
}

/// The schema of a document `{tags: [...]}`: a declared list whose one case has the given key.
fn list_shape(keys: &[(String, String)]) -> Shape {
    let fields: Vec<(String, Shape)> = keys
        .iter()
        .map(|(n, t)| {
            let st = match t.as_str() {
                "integer" => ScalarType::Integer,
                "boolean" => ScalarType::Boolean,
                _ => ScalarType::String,
            };
            (n.clone(), scalar(st))
        })
        .collect();
    let case = Case {
        name: String::new(),
        fields,
        key: keys.iter().map(|(n, _)| n.clone()).collect(),
    };
    let list = Shape {
        shape_type: ShapeType::DeclaredList {
            min_items: None,
            elements: Elements {
                choice: false,
                cases: vec![case],
            },
        },
        presence: Presence::Optional,
        nullable: false,
        has_default: false,
        default: None,
    };
    Shape {
        shape_type: ShapeType::Composite(vec![("tags".to_string(), list)]),
        presence: Presence::Optional,
        nullable: false,
        has_default: false,
        default: None,
    }
}

struct Outcome {
    ids: Vec<String>,
    code: String,
}

fn run(keys: &[(String, String)], elements: &[J], order: &[usize], a: &[String]) -> Outcome {
    let mut items = Vec::new();
    for &i in order {
        match node_of(&elements[i]) {
            Some(n) => items.push(n),
            None => {
                return Outcome {
                    ids: vec![],
                    code: "UNREPRESENTABLE".to_string(),
                }
            }
        }
    }
    let n = items.len();
    let doc = Node::new(Value::Map(vec![Entry {
        key: "tags".to_string(),
        key_pos: None,
        value: Node::new(Value::Seq(items)),
    }]));
    let shape = list_shape(keys);
    let mut ids = vec![String::new(); n];
    let mut best: Option<String> = None;
    for (i, slot) in ids.iter_mut().enumerate() {
        let at = [Step::Field("tags".to_string()), Step::Index(i)];
        // the PoC numeric profile (cic-poc-numeric/1) is phase 7 of the Engine's order: after the key checks, before the duplicate check
        let item = match &doc.value {
            Value::Map(entries) => match &entries[0].value.value {
                Value::Seq(items) => &items[i],
                _ => unreachable!("the document is built above"),
            },
            _ => unreachable!("the document is built above"),
        };
        let outcome =
            path_of(&doc, &shape, a, &at).and_then(|p| check_numeric_profile(item).map(|()| p));
        match outcome {
            Ok(p) => *slot = p.strip_prefix("$.tags").unwrap_or(&p).to_string(),
            Err(e) => {
                let code = match &e {
                    Error::Unsupported(_) => "UNSUPPORTED_SYNTAX".to_string(),
                    Error::Contract(v) => v[0].code.to_string(),
                    Error::Profile(_) => e.code().to_string(),
                    other => format!("ERR:{other:?}"),
                };
                let better = match &best {
                    None => true,
                    Some(b) => (phase(&code), &code) < (phase(b), b),
                };
                if better {
                    best = Some(code);
                }
            }
        }
    }
    Outcome {
        ids,
        code: best.unwrap_or_default(),
    }
}

fn permutations(n: usize) -> Vec<Vec<usize>> {
    if n == 0 {
        return vec![vec![]];
    }
    let mut out = Vec::new();
    for rest in permutations(n - 1) {
        for i in 0..=rest.len() {
            let mut p = rest.clone();
            p.insert(i, n - 1);
            out.push(p);
        }
    }
    out
}

/// `None` when the Forms agrees with the Engine's expectation under every permutation, else the first difference.
fn divergence(case: &J, a: &[String]) -> Option<String> {
    let keys: Vec<(String, String)> = case["keys"]
        .as_array()
        .unwrap()
        .iter()
        .map(|k| {
            (
                k["name"].as_str().unwrap().to_string(),
                k["type"].as_str().unwrap().to_string(),
            )
        })
        .collect();
    let elements = case["elements"].as_array().unwrap();
    let want_error = case["expect"]["error"].as_str();
    for order in permutations(elements.len()) {
        let got = run(&keys, elements, &order, a);
        if let Some(want) = want_error {
            if got.code != want {
                return Some(format!(
                    "order {order:?}: want refusal {want}, Forms gave code={:?} ids={:?}",
                    got.code, got.ids
                ));
            }
            continue;
        }
        let want_ids: Vec<&str> = case["expect"]["identities"]
            .as_array()
            .unwrap()
            .iter()
            .map(|v| v.as_str().unwrap())
            .collect();
        if !got.code.is_empty() {
            return Some(format!(
                "order {order:?}: want identities {want_ids:?}, Forms refused {}",
                got.code
            ));
        }
        for (pos, &idx) in order.iter().enumerate() {
            if got.ids[pos] != want_ids[idx] {
                return Some(format!(
                    "order {order:?}: element {idx}: want {:?}, Forms gave {:?}",
                    want_ids[idx], got.ids[pos]
                ));
            }
        }
    }
    None
}

#[test]
fn the_shared_element_identity_vectors() {
    let root = std::env::var_os("CIC_FORMS_ROOT").map_or_else(
        || std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
        std::path::PathBuf::from,
    );
    let file: J = serde_json::from_str(
        &std::fs::read_to_string(root.join("testdata/p5/elemid-vectors.json")).unwrap(),
    )
    .unwrap();
    let cases = file["cases"].as_array().unwrap();
    assert!(
        file["contract"] == "cic-elemid/1" && cases.len() == 60,
        "the vector file is not the pinned one"
    );
    let a: Vec<String> = [
        "value",
        "access",
        "modify",
        "inherit",
        "default_injection",
        "conformance",
    ]
    .iter()
    .map(|s| (*s).to_string())
    .collect();
    let (mut agree, mut diverged) = (0, 0);
    let mut problems = Vec::new();
    for case in cases {
        let id = case["id"].as_str().unwrap();
        let listed = KNOWN_DIVERGENCE.iter().find(|(k, _)| *k == id);
        match (divergence(case, &a), listed) {
            (None, Some((_, why))) => problems.push(format!("{id}: listed as a known divergence ({why}) but now agrees: remove it from the list")),
            (None, None) => agree += 1,
            (Some(d), None) => problems.push(format!("{id}: unlisted divergence: {d}")),
            (Some(_), Some(_)) => diverged += 1,
        }
    }
    for (id, _) in KNOWN_DIVERGENCE {
        assert!(
            cases.iter().any(|c| c["id"] == *id),
            "known divergence {id} names no vector"
        );
    }
    assert!(problems.is_empty(), "{}", problems.join("\n"));
    eprintln!(
        "{agree} agree, {diverged} listed divergences, of {} vectors",
        cases.len()
    );
}
