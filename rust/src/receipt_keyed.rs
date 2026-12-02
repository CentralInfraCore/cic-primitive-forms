//! The keyed receipt (WP-4, decision 1b of `docs/wp4/wp4-keyed-object-shape-brief.md`). The Go peer is `go/receipt_keyed.go`, whose comment is the full contract.
//!
//! A keyed object has one provenance per top-level field, so a schema default inside a list element has no home in the engine's receipt (its verifier binds an
//! `applied_defaults` path to an object key and requires that field to be `schema_default`; a list field is authored as a whole). The receipt is therefore two
//! documents: the engine-form receipt (what the flat receipt is for the top-level scalar defaults, verified unchanged by the engine; its `output_digest` is
//! the digest of the keyed object) and the [`ElementEvidence`] (the schema defaults of the fields of list elements, each an ADR 0006 path with the digest of
//! the value), bound to the object by its `output_digest` and to the receipt by the digest of the receipt document.
//!
//! The binding is checked by recomputation in this crate ([`verify_keyed_receipt`]), from the schema and the authored document, not from the object or from
//! the evidence. That is a Forms-side check; the engine's receipt shape is closed and does not see the evidence.

use std::collections::BTreeMap;

use crate::canonical::{canonical_bytes, canonical_digest};
use crate::listitem::identify;
use crate::materialize::{text, MaterializeError, Materialized, MATERIALIZE_NO_DOCUMENT};
use crate::materialize_keyed::{
    element_path, lookup, materialize_keyed, split_marker, PoCDocument,
};
use crate::node::{Node, Value};
use crate::receipt::{
    check_digest, check_text, int, map, one_segment, refused, EngineIdentity, FlatReceipt,
    ReceiptError, ReleaseFixture, RECEIPT_ENGINE_FIELD, RECEIPT_PATH_NOT_ONE_SEGMENT,
    RECEIPT_RELEASE_FIELD, RECEIPT_SCHEMA_VERSION_EMPTY,
};
use crate::schema::{compile_schema, SchemaInput};
use crate::schema_identity::{bind_schema_identity, IdentityFailure};
use crate::validate::{Shape, ShapeType};

/// The receipt's `output_digest` is not the digest of the object.
pub const EVIDENCE_RECEIPT_OBJECT: &str = "evidence_receipt_object";
/// The evidence's `output_digest` is not the digest of the object.
pub const EVIDENCE_OBJECT: &str = "evidence_object";
/// The evidence's `receipt_digest` is not the digest of the receipt document.
pub const EVIDENCE_RECEIPT: &str = "evidence_receipt";
/// An entry the schema and the authored document require is not in the evidence.
pub const EVIDENCE_MISSING: &str = "evidence_missing";
/// The evidence holds an entry the schema and the authored document do not require.
pub const EVIDENCE_EXTRA: &str = "evidence_extra";
/// An entry's value digest is not the digest of the schema default.
pub const EVIDENCE_VALUE: &str = "evidence_value";
/// The entries are not in byte order of their path.
pub const EVIDENCE_ORDER: &str = "evidence_order";
/// The evidence's digest is not the digest of its canonical text.
pub const EVIDENCE_DIGEST: &str = "evidence_digest";

/// The schema default of one field of one list element.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct EvidenceEntry {
    /// The ADR 0006 path of the element field.
    pub path: String,
    /// The digest of the canonical bytes of the value.
    pub value_digest: String,
}

/// The element-level evidence of a keyed receipt.
#[derive(Debug, Clone)]
pub struct ElementEvidence {
    /// The `output_digest` of the object it is evidence for.
    pub output_digest: String,
    /// The digest of the receipt document it goes with.
    pub receipt_digest: String,
    /// The schema defaults of element fields, in byte order of the path.
    pub applied: Vec<EvidenceEntry>,
    /// The canonical bytes of `{"element_evidence": ...}` as text.
    pub document: String,
    /// The digest of `document`.
    pub digest: String,
}

/// The engine-form receipt of a keyed object and the element evidence that goes with it.
#[derive(Debug, Clone)]
pub struct KeyedReceipt {
    /// The engine-form receipt.
    pub receipt: FlatReceipt,
    /// The schema defaults inside list elements.
    pub evidence: ElementEvidence,
}

/// Why a keyed receipt does not verify: one of the `EVIDENCE_*` reasons and the path it is about (empty when there is none).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct KeyedReceiptError {
    /// The reason.
    pub reason: &'static str,
    /// The path or field the refusal is about.
    pub field: String,
}

/// A [`KeyedReceiptError`] with `reason` about `field`.
fn kerr(reason: &'static str, field: &str) -> KeyedReceiptError {
    KeyedReceiptError {
        reason,
        field: field.to_string(),
    }
}

/// The canonical text of the evidence and its digest.
fn evidence_document(
    output_digest: &str,
    receipt_digest: &str,
    applied: &[EvidenceEntry],
) -> Result<(String, String), ReceiptError> {
    let items = applied
        .iter()
        .map(|e| {
            map(vec![
                ("path", text(&e.path)),
                ("rule", text("schema-default")),
                ("value_digest", text(&e.value_digest)),
            ])
        })
        .collect();
    let body = map(vec![
        ("evidence_schema_version", int(1)),
        ("output_digest", text(output_digest)),
        ("receipt_digest", text(receipt_digest)),
        ("applied_defaults", Node::new(Value::Seq(items))),
    ]);
    let bytes =
        canonical_bytes(&map(vec![("element_evidence", body)])).map_err(ReceiptError::Canonical)?;
    Ok((
        String::from_utf8_lossy(&bytes).into_owned(),
        canonical_digest(&bytes),
    ))
}

/// What the evidence must hold: for every element of every written list of the authored document, every field of the element's case that the element does not
/// write and the schema gives a default, at its path and with the digest of the default. It reads the schema and the authored document and nothing built.
fn expected_element_evidence(
    declared: &[(String, Shape)],
    authored: &Node,
    a: &[String],
) -> Result<Vec<EvidenceEntry>, ReceiptError> {
    let mut out = Vec::new();
    for (name, shape) in declared {
        let elements = match &shape.shape_type {
            ShapeType::DeclaredList { elements, .. } => elements,
            _ => {
                continue;
            }
        };
        let items = match lookup(authored, name) {
            Some(Node {
                value: Value::Seq(items),
                ..
            }) => items,
            _ => {
                continue;
            }
        };
        for rec in items {
            let (case, id) = match identify(rec, elements, a) {
                Ok((case, id)) => (case, id),
                _ => {
                    continue;
                }
            };
            for (cf, cs) in &case.fields {
                let default = match &cs.default {
                    Some(default) => default,
                    _ => continue,
                };
                if lookup(rec, cf).is_some() {
                    continue;
                }
                let path = element_path(name, &id, Some(cf));
                let bytes = canonical_bytes(&default.0).map_err(ReceiptError::Canonical)?;
                out.push(EvidenceEntry {
                    path,
                    value_digest: canonical_digest(&bytes),
                });
            }
        }
    }
    out.sort_by(|x, y| x.path.cmp(&y.path));
    Ok(out)
}

/// Makes the keyed receipt of `doc` against `input`, as a fixture (the comment of [`crate::receipt_flat_fixture`] applies to the release and the engine fields).
///
/// # Errors
/// A [`ReceiptError`] as for the flat receipt.
pub fn receipt_keyed_fixture(
    input: &SchemaInput<'_>,
    doc: Option<&PoCDocument>,
    a: &[String],
    capabilities: &BTreeMap<String, String>,
    release: &ReleaseFixture,
    engine: &EngineIdentity,
) -> Result<KeyedReceipt, ReceiptError> {
    let compiled =
        compile_schema(input).map_err(|e| ReceiptError::Identity(IdentityFailure::Schema(e)))?;
    let claimed = format!("sha256:{}", input.sha256);
    let (schema_name, schema_digest) = bind_schema_identity(
        input.bytes,
        Some(&claimed),
        Some(&compiled.namespace),
        Some(&compiled.kind),
    )
    .map_err(|e| ReceiptError::Identity(IdentityFailure::Identity(e)))?;
    check_text(
        &compiled.version,
        RECEIPT_SCHEMA_VERSION_EMPTY,
        "schema_version",
    )?;
    for (v, n) in [
        (&release.primitive_release, "primitive_release"),
        (&release.primitive_source_commit, "primitive_source_commit"),
    ] {
        check_text(v, RECEIPT_RELEASE_FIELD, n)?;
    }
    for (v, n) in [
        (&release.primitive_build_hash, "primitive_build_hash"),
        (&release.grammar_sha256, "grammar_sha256"),
        (&release.grammar_schema_sha256, "grammar_schema_sha256"),
    ] {
        check_digest(v, RECEIPT_RELEASE_FIELD, n)?;
    }
    check_text(&engine.identity, RECEIPT_ENGINE_FIELD, "engine_identity")?;
    check_text(&engine.version, RECEIPT_ENGINE_FIELD, "engine_version")?;
    let pdoc = match doc {
        Some(pdoc) => pdoc,
        _ => {
            return Err(ReceiptError::Materialize(MaterializeError {
                reason: MATERIALIZE_NO_DOCUMENT,
                field: String::new(),
            }));
        }
    };
    let materialized = materialize_keyed(doc, &compiled.root, a, capabilities)
        .map_err(ReceiptError::Materialize)?;
    for f in &materialized.fields {
        if !one_segment(&f.key) {
            return Err(refused(RECEIPT_PATH_NOT_ONE_SEGMENT, &f.key));
        }
    }
    let authored_bytes = canonical_bytes(&pdoc.0).map_err(ReceiptError::Canonical)?;
    let mut defaults: Vec<(String, String)> = Vec::new();
    let mut binding = BTreeMap::new();
    for f in &materialized.fields {
        if f.provenance != "schema_default" {
            continue;
        }
        let path = format!("$.{}", f.key);
        let value = match &f.value {
            Some(value) => value,
            _ => continue,
        };
        let bytes = canonical_bytes(value).map_err(ReceiptError::Canonical)?;
        defaults.push((path.clone(), canonical_digest(&bytes)));
        binding.insert(path, f.key.clone());
    }
    let applied = Node::new(Value::Seq(
        defaults
            .iter()
            .map(|(path, digest)| {
                map(vec![
                    ("path", text(path)),
                    ("rule", text("schema-default")),
                    ("value_digest", text(digest)),
                ])
            })
            .collect(),
    ));
    let body = map(vec![
        ("receipt_schema_version", int(1)),
        ("grammar_sha256", text(&release.grammar_sha256)),
        (
            "grammar_schema_sha256",
            text(&release.grammar_schema_sha256),
        ),
        ("primitive_release", text(&release.primitive_release)),
        (
            "primitive_source_commit",
            text(&release.primitive_source_commit),
        ),
        ("primitive_build_hash", text(&release.primitive_build_hash)),
        ("schema_name", text(&schema_name)),
        ("schema_version", text(&compiled.version)),
        ("schema_digest", text(&schema_digest)),
        ("engine_identity", text(&engine.identity)),
        ("engine_version", text(&engine.version)),
        ("input_digest", text(&canonical_digest(&authored_bytes))),
        ("output_digest", text(&materialized.output_digest)),
        ("applied_defaults", applied),
        ("derived_values", Node::new(Value::Seq(Vec::new()))),
    ]);
    let bytes =
        canonical_bytes(&map(vec![("materialization", body)])).map_err(ReceiptError::Canonical)?;
    let declared = match &compiled.root.shape_type {
        ShapeType::Composite(d) => d,
        _ => unreachable!("materialize_keyed refuses a root that is not composite"),
    };
    let (authored, _) = split_marker(&pdoc.0, declared).map_err(ReceiptError::Materialize)?;
    let applied_el = expected_element_evidence(declared, &authored, a)?;
    let receipt = FlatReceipt {
        digest: canonical_digest(&bytes),
        document: String::from_utf8_lossy(&bytes).into_owned(),
        binding,
        authored_input: String::from_utf8_lossy(&authored_bytes).into_owned(),
        materialized,
    };
    let (document, digest) = evidence_document(
        &receipt.materialized.output_digest,
        &receipt.digest,
        &applied_el,
    )?;
    let evidence = ElementEvidence {
        output_digest: receipt.materialized.output_digest.clone(),
        receipt_digest: receipt.digest.clone(),
        applied: applied_el,
        document,
        digest,
    };
    Ok(KeyedReceipt { receipt, evidence })
}

/// The `output_digest` member of an engine-form receipt document, empty when the text has none.
fn receipt_output_digest(document: &str) -> &str {
    const KEY: &str = "\"output_digest\":\"";
    let i = match document.find(KEY) {
        Some(i) => i,
        _ => {
            return "";
        }
    };
    let rest = &document[i + KEY.len()..];
    rest.find('"').map_or("", |j| &rest[..j])
}

/// Checks the keyed receipt against the object the caller holds (`object`, made by `materialize_keyed`), the schema (`root`) and the authored document, and
/// returns the first refusal in the order of the Go comment. The object digest is the caller's, not the receipt's own, so a receipt of another object is
/// refused; the evidence is compared to what is recomputed from `root` and `doc`, never to the object or to itself.
///
/// # Errors
/// A [`KeyedReceiptError`].
pub fn verify_keyed_receipt(
    kr: &KeyedReceipt,
    object: &Materialized,
    root: &Shape,
    doc: &PoCDocument,
    a: &[String],
) -> Result<(), KeyedReceiptError> {
    let want_object = &object.output_digest;
    if receipt_output_digest(&kr.receipt.document) != want_object {
        return Err(kerr(EVIDENCE_RECEIPT_OBJECT, ""));
    }
    let ev = &kr.evidence;
    if &ev.output_digest != want_object {
        return Err(kerr(EVIDENCE_OBJECT, ""));
    }
    if ev.receipt_digest != canonical_digest(kr.receipt.document.as_bytes()) {
        return Err(kerr(EVIDENCE_RECEIPT, ""));
    }
    let declared = match &root.shape_type {
        ShapeType::Composite(declared) => declared,
        _ => {
            return Err(kerr(EVIDENCE_OBJECT, ""));
        }
    };
    let (authored, _) =
        split_marker(&doc.0, declared).map_err(|e| kerr(EVIDENCE_MISSING, e.reason))?;
    let want =
        expected_element_evidence(declared, &authored, a).map_err(|_| kerr(EVIDENCE_VALUE, ""))?;
    for w in ev.applied.windows(2) {
        if w[0].path >= w[1].path {
            return Err(kerr(EVIDENCE_ORDER, &w[1].path));
        }
    }
    for w in &want {
        match ev.applied.iter().find(|e| e.path == w.path) {
            None => return Err(kerr(EVIDENCE_MISSING, &w.path)),
            Some(e) if e.value_digest != w.value_digest => {
                return Err(kerr(EVIDENCE_VALUE, &w.path))
            }
            Some(_) => {}
        }
    }
    for e in &ev.applied {
        if !want.iter().any(|w| w.path == e.path) {
            return Err(kerr(EVIDENCE_EXTRA, &e.path));
        }
    }
    match evidence_document(&ev.output_digest, &ev.receipt_digest, &ev.applied) {
        Ok((text, digest)) if text == ev.document && digest == ev.digest => Ok(()),
        _ => Err(kerr(EVIDENCE_DIGEST, "")),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::access::sha256_hex;
    use crate::parse_poc_document;

    /// The shared keyed cases file.
    fn load() -> serde_json::Value {
        let root = std::env::var_os("CIC_FORMS_ROOT").map_or_else(
            || std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
            std::path::PathBuf::from,
        );
        let t = std::fs::read_to_string(root.join("testdata/p5/materialize-keyed.json")).unwrap();
        serde_json::from_str(&t).unwrap()
    }

    /// The keyed receipt of the shared case `id`, with the schema root, the document and the key set `a`.
    fn made(id: &str) -> (KeyedReceipt, Shape, PoCDocument, Vec<String>) {
        let f = load();
        let a: Vec<String> = f["access_keys"]
            .as_array()
            .unwrap()
            .iter()
            .map(|s| s.as_str().unwrap().to_string())
            .collect();
        let c = f["cases"]
            .as_array()
            .unwrap()
            .iter()
            .find(|c| c["id"] == id)
            .unwrap();
        let schema = f["schemas"][c["schema"].as_str().unwrap()]
            .as_str()
            .unwrap();
        let sha = sha256_hex(schema.as_bytes());
        let input = SchemaInput {
            bytes: schema.as_bytes(),
            sha256: &sha,
            grammar: f["grammar"].as_str().unwrap(),
            surface: "config_surface",
        };
        let compiled = compile_schema(&input).unwrap();
        let doc = parse_poc_document(c["yaml"].as_str().unwrap()).unwrap();
        let caps: BTreeMap<String, String> = c["capabilities"]
            .as_object()
            .unwrap()
            .iter()
            .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string()))
            .collect();
        let digest = format!("sha256:{}", "a".repeat(64));
        let release = ReleaseFixture {
            primitive_release: "r".into(),
            primitive_source_commit: "c".into(),
            primitive_build_hash: digest.clone(),
            grammar_sha256: digest.clone(),
            grammar_schema_sha256: digest,
        };
        let engine = EngineIdentity {
            identity: "forms-go".into(),
            version: "0".into(),
        };
        let kr = receipt_keyed_fixture(&input, Some(&doc), &a, &caps, &release, &engine).unwrap();
        (kr, compiled.root, doc, a)
    }

    /// The evidence of `kr` with its text and digest made again from its fields.
    fn resign(kr: &mut KeyedReceipt) {
        let (d, g) = evidence_document(
            &kr.evidence.output_digest,
            &kr.evidence.receipt_digest,
            &kr.evidence.applied,
        )
        .unwrap();
        kr.evidence.document = d;
        kr.evidence.digest = g;
    }

    /// The shared keyed receipt checks of the Go peer (`TestAKeyedReceiptVerifiesAndTheEvidenceHoldsTheElementDefaults` and
    /// `TestAKeyedReceiptIsRefusedWhenItDoesNotBelongToTheObject`), and the cross-language golden.
    #[test]
    fn a_keyed_receipt_verifies_and_every_binding_failure_is_refused() {
        let (good, root, doc, a) = made("keyed.list-two-elements");
        let obj = good.receipt.materialized.clone();
        verify_keyed_receipt(&good, &obj, &root, &doc, &a).unwrap();
        let paths: Vec<&str> = good
            .evidence
            .applied
            .iter()
            .map(|e| e.path.as_str())
            .collect();
        assert_eq!(
            paths,
            [
                "$.routes[{to=\"10.0.0.0/8\"}].metric",
                "$.routes[{to=\"192.168.0.0/16\"}].metric"
            ]
        );
        assert_eq!(good.receipt.binding.len(), 1);
        let (other, _, _, _) = made("keyed.minimal-omits-the-optional-fields-with-no-default");
        let zero = format!("sha256:{}", "0".repeat(64));
        let first = "$.routes[{to=\"10.0.0.0/8\"}].metric";
        let second = "$.routes[{to=\"192.168.0.0/16\"}].metric";
        let via = "$.routes[{to=\"10.0.0.0/8\"}].via";
        let mut cases: Vec<(&str, &str, &str, KeyedReceipt)> = Vec::new();
        let mut k = good.clone();
        k.receipt = other.receipt.clone();
        cases.push(("receipt of another object", EVIDENCE_RECEIPT_OBJECT, "", k));
        let mut k = good.clone();
        k.evidence = other.evidence.clone();
        cases.push(("evidence of another object", EVIDENCE_OBJECT, "", k));
        let mut k = good.clone();
        k.evidence.receipt_digest = other.receipt.digest.clone();
        cases.push(("evidence of another receipt", EVIDENCE_RECEIPT, "", k));
        let mut k = good.clone();
        k.evidence.applied.truncate(1);
        resign(&mut k);
        cases.push(("an entry is missing", EVIDENCE_MISSING, second, k));
        let mut k = good.clone();
        k.evidence.applied.clear();
        resign(&mut k);
        cases.push(("all entries are missing", EVIDENCE_MISSING, first, k));
        let mut k = good.clone();
        k.evidence.applied.push(EvidenceEntry {
            path: via.into(),
            value_digest: good.evidence.applied[0].value_digest.clone(),
        });
        k.evidence.applied.sort_by(|x, y| x.path.cmp(&y.path));
        resign(&mut k);
        cases.push(("an extra entry", EVIDENCE_EXTRA, via, k));
        let mut k = good.clone();
        k.evidence.applied[0].value_digest = zero;
        resign(&mut k);
        cases.push(("a wrong value digest", EVIDENCE_VALUE, first, k));
        let mut k = good.clone();
        k.evidence.applied.swap(0, 1);
        resign(&mut k);
        cases.push(("entries out of order", EVIDENCE_ORDER, first, k));
        let mut k = good.clone();
        k.evidence.document.push(' ');
        cases.push(("a tampered evidence text", EVIDENCE_DIGEST, "", k));
        for (name, reason, field, k) in cases {
            let e = verify_keyed_receipt(&k, &obj, &root, &doc, &a).unwrap_err();
            assert_eq!((e.reason, e.field.as_str()), (reason, field), "{name}");
        }
    }

    /// Both languages make byte-identical keyed receipts: the digests of the receipt, the evidence and the object of every accepted shared case equal the
    /// golden that the Go peer writes.
    #[test]
    fn keyed_receipts_match_the_cross_language_golden() {
        let root = std::env::var_os("CIC_FORMS_ROOT").map_or_else(
            || std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
            std::path::PathBuf::from,
        );
        let t =
            std::fs::read_to_string(root.join("testdata/p5/receipt-keyed-golden.json")).unwrap();
        let golden: BTreeMap<String, Vec<String>> = serde_json::from_str(&t).unwrap();
        assert_eq!(golden.len(), 7);
        for (id, want) in &golden {
            let (kr, _, _, _) = made(id);
            let got = vec![
                kr.receipt.digest.clone(),
                kr.evidence.digest.clone(),
                kr.receipt.materialized.output_digest.clone(),
            ];
            assert_eq!(&got, want, "{id}");
        }
    }
}
