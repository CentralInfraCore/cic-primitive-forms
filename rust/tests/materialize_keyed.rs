//! The shared keyed-materialization cases (`testdata/p5/materialize-keyed.json`, written by `tools/p5/materialize_keyed_cases.py`, whose expectations are
//! computed by Python and not by this crate). The Go peer is `go/materialize_keyed_test.go`.

use cic_primitive_forms::access::sha256_hex;
use cic_primitive_forms::{
    compile_schema, materialize_flat, materialize_keyed, parse, parse_poc_document, SchemaInput,
    MATERIALIZE_NOT_FLAT, MATERIALIZE_NO_DOCUMENT,
};
use serde_json::Value as J;
use std::collections::BTreeMap;
use std::path::PathBuf;

fn repo_root() -> PathBuf {
    std::env::var_os("CIC_FORMS_ROOT").map_or_else(
        || PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
        PathBuf::from,
    )
}

fn load() -> J {
    let text =
        std::fs::read_to_string(repo_root().join("testdata/p5/materialize-keyed.json")).unwrap();
    serde_json::from_str(&text).unwrap()
}

fn strings(v: &J) -> Vec<String> {
    v.as_array()
        .unwrap()
        .iter()
        .map(|s| s.as_str().unwrap().to_string())
        .collect()
}

fn compile(file: &J, schema: &str) -> cic_primitive_forms::CompiledSchema {
    let text = file["schemas"][schema].as_str().unwrap();
    compile_schema(&SchemaInput {
        bytes: text.as_bytes(),
        sha256: &sha256_hex(text.as_bytes()),
        grammar: file["grammar"].as_str().unwrap(),
        surface: "config_surface",
    })
    .unwrap_or_else(|e| panic!("{schema}: {e:?}"))
}

#[test]
fn the_shared_keyed_materialize_cases() {
    let file = load();
    let a = strings(&file["access_keys"]);
    let (mut accepted, mut refused, mut parse_refused) = (0, 0, 0);
    for c in file["cases"].as_array().unwrap() {
        let id = c["id"].as_str().unwrap();
        let compiled = compile(&file, c["schema"].as_str().unwrap());
        let doc = parse_poc_document(c["yaml"].as_str().unwrap());
        let expect = &c["expect"];
        if expect.get("parse_refused").is_some() {
            parse_refused += 1;
            assert!(doc.is_err(), "{id}: the profile must refuse this document");
            continue;
        }
        let doc = doc.unwrap_or_else(|e| panic!("{id}: {e:?}"));
        let caps: BTreeMap<String, String> = c["capabilities"]
            .as_object()
            .unwrap()
            .iter()
            .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string()))
            .collect();
        let got = materialize_keyed(Some(&doc), &compiled.root, &a, &caps);
        if let Some(r) = expect.get("refused") {
            refused += 1;
            let e = got.expect_err(id);
            let want = strings(r);
            assert_eq!(
                [e.reason.to_string(), e.field.clone()].as_slice(),
                want.as_slice(),
                "{id}"
            );
            continue;
        }
        accepted += 1;
        let got = got.unwrap_or_else(|e| panic!("{id}: {e}"));
        assert_eq!(got.expected_keys, strings(&expect["expected_keys"]), "{id}");
        assert_eq!(
            got.projection_json,
            expect["projection"].as_str().unwrap(),
            "{id}"
        );
        assert_eq!(
            got.output_digest,
            expect["output_digest"].as_str().unwrap(),
            "{id}"
        );
    }
    assert_eq!(
        (accepted, refused, parse_refused),
        (6, 19, 2),
        "accepted, refused and parse_refused cases"
    );
}

#[test]
fn a_missing_document_is_refused() {
    let file = load();
    let compiled = compile(&file, "keyed");
    let e = materialize_keyed(
        None,
        &compiled.root,
        &strings(&file["access_keys"]),
        &BTreeMap::new(),
    )
    .unwrap_err();
    assert_eq!((e.reason, e.field.as_str()), (MATERIALIZE_NO_DOCUMENT, ""));
}

#[test]
fn the_flat_entry_point_keeps_refusing_a_keyed_list() {
    let file = load();
    let compiled = compile(&file, "keyed");
    let doc = parse("type: t\n").unwrap();
    let caps = BTreeMap::from([("type".to_string(), "implemented".to_string())]);
    let e = materialize_flat(
        Some(&doc),
        &compiled.root,
        &strings(&file["access_keys"]),
        &caps,
    )
    .unwrap_err();
    assert_eq!(
        (e.reason, e.field.as_str()),
        (MATERIALIZE_NOT_FLAT, "routes")
    );
}
