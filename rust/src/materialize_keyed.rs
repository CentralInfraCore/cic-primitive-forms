//! Materialize a PoC document with keyed lists and authored absences (WP-4 C and D; owner decisions of 2026-12-02, `docs/wp4/wp4-owner-decisions.md` items
//! 1, 2, 2b and 4). The Go peer is `go/materialize_keyed.go`, whose comment is the full contract; the shared cases are `testdata/p5/materialize-keyed.json`
//! (expectations computed by `tools/p5/materialize_keyed_cases.py`, not by this crate).
//!
//! In short: the input is a [`PoCDocument`] that only [`parse_poc_document`] makes; a keyed list is materialized element by element under the ADR 0006
//! canonical path of each field; an optional field the document leaves out is not materialized (omission is "not declared"); an authored absence is the
//! document-level marker `authored_absent: [name, ...]` and gives a field with the provenance `authored` and no value; the capability map is keyed by the
//! materialized key. The key set it is complete against is derived from the schema and the authored document, not from the built fields. The order of the checks is the one in the Go comment: schema, document, marker, validation and defaults, fields, capabilities, bytes.

use std::collections::BTreeMap;

use crate::canonical::{canonical_bytes, canonical_digest, CanonicalError};
use crate::defaults::{apply_defaults, VALUE_DEFAULT};
use crate::error::Error;
use crate::listitem::identify;
use crate::materialize::{
    projection, refuse, MaterializeError, Materialized, MaterializedField, CAPABILITIES,
    MATERIALIZE_CAPABILITY_MISSING, MATERIALIZE_CAPABILITY_UNDECLARED,
    MATERIALIZE_CAPABILITY_UNKNOWN, MATERIALIZE_INVALID_DOCUMENT, MATERIALIZE_NOT_FLAT,
    MATERIALIZE_NO_DOCUMENT, MATERIALIZE_SET, MATERIALIZE_UNSUPPORTED, PROVENANCE_AUTHORED,
    PROVENANCE_SCHEMA_DEFAULT,
};
use crate::node::{Node, Value};
use crate::parse::parse_poc;
use crate::recognize::{logical_path, Seg};
use crate::validate::{Presence, Shape, ShapeType};

/// The reserved top-level name of the document-level authored absence marker.
pub const AUTHORED_ABSENT_MARKER: &str = "authored_absent";

/// The built fields and the key set derived from the schema and the authored document differ; the field is the first differing key.
pub const MATERIALIZE_INCOMPLETE: &str = "incomplete_object";
/// A declared list the document writes as an empty sequence.
pub const MATERIALIZE_EMPTY_LIST: &str = "empty_list";
/// The schema declares a top-level field named like the marker.
pub const MATERIALIZE_RESERVED_NAME: &str = "reserved_name";
/// The marker is not a non-empty sequence of strings.
pub const MATERIALIZE_ABSENT_SYNTAX: &str = "authored_absent_syntax";
/// The marker names a field the schema does not declare at the top level.
pub const MATERIALIZE_ABSENT_UNKNOWN: &str = "authored_absent_unknown";
/// The marker names a field twice.
pub const MATERIALIZE_ABSENT_DUPLICATE: &str = "authored_absent_duplicate";
/// The marker names a mandatory field.
pub const MATERIALIZE_ABSENT_MANDATORY: &str = "authored_absent_mandatory";
/// The marker names a field that has a schema default.
pub const MATERIALIZE_ABSENT_DEFAULTED: &str = "authored_absent_defaulted";
/// The marker names a field the document also writes.
pub const MATERIALIZE_ABSENT_AND_VALUE: &str = "authored_absent_and_value";

/// A document read under the PoC numeric profile. Only [`parse_poc_document`] makes one.
#[derive(Debug, Clone)]
pub struct PoCDocument(Node);

/// Reads `text` as [`parse_poc`] does and keeps the result as a [`PoCDocument`].
///
/// # Errors
/// The error of `parse_poc`.
pub fn parse_poc_document(text: &str) -> Result<PoCDocument, Error> {
    parse_poc(text).map(PoCDocument)
}

/// The value of the first entry named `name` of a mapping node.
fn lookup<'a>(n: &'a Node, name: &str) -> Option<&'a Node> {
    match &n.value {
        Value::Map(entries) => entries.iter().find(|e| e.key == name).map(|e| &e.value),
        _ => None,
    }
}

/// Whether every field of every case of a declared list is a scalar position.
fn elements_are_scalar(els: &crate::listitem::Elements) -> bool {
    els.cases.iter().all(|c| {
        c.fields.iter().all(|(_, s)| {
            !matches!(
                s.shape_type,
                ShapeType::Composite(_)
                    | ShapeType::List { .. }
                    | ShapeType::DeclaredList { .. }
                    | ShapeType::Set { .. }
            )
        })
    })
}

/// The document without the marker entry, and the names the marker declares absent (in marker order); the marker is checked against the schema fields.
fn split_marker(
    doc: &Node,
    declared: &[(String, Shape)],
) -> Result<(Node, Vec<String>), MaterializeError> {
    let Some(marker) = lookup(doc, AUTHORED_ABSENT_MARKER) else {
        return Ok((doc.clone(), Vec::new()));
    };
    let items = match &marker.value {
        Value::Seq(items) if !items.is_empty() => items,
        _ => return Err(refuse(MATERIALIZE_ABSENT_SYNTAX, "")),
    };
    let mut written = Vec::with_capacity(items.len());
    for it in items {
        match &it.value {
            Value::Str(s) => written.push(s.as_str()),
            _ => return Err(refuse(MATERIALIZE_ABSENT_SYNTAX, "")),
        }
    }
    let mut names: Vec<String> = Vec::new();
    for name in written {
        let Some((_, shape)) = declared.iter().find(|(n, _)| n == name) else {
            return Err(refuse(MATERIALIZE_ABSENT_UNKNOWN, name));
        };
        if names.iter().any(|n| n == name) {
            return Err(refuse(MATERIALIZE_ABSENT_DUPLICATE, name));
        }
        if shape.presence == Presence::Mandatory {
            return Err(refuse(MATERIALIZE_ABSENT_MANDATORY, name));
        }
        if shape.has_default {
            return Err(refuse(MATERIALIZE_ABSENT_DEFAULTED, name));
        }
        if lookup(doc, name).is_some() {
            return Err(refuse(MATERIALIZE_ABSENT_AND_VALUE, name));
        }
        names.push(name.to_string());
    }
    let mut rest = doc.clone();
    if let Value::Map(entries) = &mut rest.value {
        entries.retain(|e| e.key != AUTHORED_ABSENT_MARKER);
    }
    Ok((rest, names))
}

/// Materializes a PoC document, which may hold keyed lists and authored absences, against `root`. `a` and `capabilities` are as for
/// [`crate::materialize_flat`], except that `capabilities` is keyed by the materialized key (the canonical path).
///
/// # Errors
/// A [`MaterializeError`] with the reason of the Go comment.
pub fn materialize_keyed(
    doc: Option<&PoCDocument>,
    root: &Shape,
    a: &[String],
    capabilities: &BTreeMap<String, String>,
) -> Result<Materialized, MaterializeError> {
    materialize_keyed_with(doc, root, a, capabilities, None)
}

/// [`materialize_keyed`] with a seam for the completeness proof: `drop`, when given, removes the built fields whose key it accepts, after they are built and
/// before the completeness check, which stands for a materializer that loses a field. Only the tests give one.
fn materialize_keyed_with(
    doc: Option<&PoCDocument>,
    root: &Shape,
    a: &[String],
    capabilities: &BTreeMap<String, String>,
    drop: Option<&dyn Fn(&str) -> bool>,
) -> Result<Materialized, MaterializeError> {
    let declared = match &root.shape_type {
        ShapeType::Composite(declared) => declared,
        _ => return Err(refuse(MATERIALIZE_NOT_FLAT, "")),
    };
    for (name, shape) in declared {
        match &shape.shape_type {
            ShapeType::Composite(_) | ShapeType::List { .. } => {
                return Err(refuse(MATERIALIZE_NOT_FLAT, name))
            }
            ShapeType::Set { .. } => return Err(refuse(MATERIALIZE_SET, name)),
            ShapeType::DeclaredList { elements, .. } => {
                if !elements_are_scalar(elements) {
                    return Err(refuse(MATERIALIZE_NOT_FLAT, name));
                }
            }
            ShapeType::Scalar(_) | ShapeType::Opaque => {}
        }
        if name == AUTHORED_ABSENT_MARKER {
            return Err(refuse(MATERIALIZE_RESERVED_NAME, name));
        }
    }
    let Some(PoCDocument(doc)) = doc else {
        return Err(refuse(MATERIALIZE_NO_DOCUMENT, ""));
    };
    let (authored, marked) = split_marker(doc, declared)?;
    let defaulted = apply_defaults(Some(&authored), root, a)
        .map_err(|_| refuse(MATERIALIZE_UNSUPPORTED, ""))?;
    let Some(document) = defaulted.document.as_ref() else {
        return Err(refuse(MATERIALIZE_INVALID_DOCUMENT, ""));
    };
    let provenance_of = |path: &str| {
        if defaulted
            .origins
            .iter()
            .any(|o| o.path == path && o.origin == VALUE_DEFAULT)
        {
            PROVENANCE_SCHEMA_DEFAULT
        } else {
            PROVENANCE_AUTHORED
        }
    };
    let mut fields: Vec<MaterializedField> = Vec::new();
    let make =
        |path: Vec<Seg>, top: &str, v: &Node| -> Result<MaterializedField, MaterializeError> {
            if matches!(v.value, Value::Map(_) | Value::Seq(_)) {
                return Err(refuse(MATERIALIZE_NOT_FLAT, top));
            }
            let key = logical_path(&path).unwrap_or_default();
            if key.is_empty() {
                return Err(refuse(MATERIALIZE_UNSUPPORTED, top));
            }
            Ok(MaterializedField {
                provenance: provenance_of(&key),
                key,
                capability: String::new(),
                value: Some(v.clone()),
            })
        };
    for (name, shape) in declared {
        if marked.iter().any(|m| m == name) {
            let key = logical_path(&vec![Seg::Field(name.clone())]).unwrap_or_default();
            if key.is_empty() {
                return Err(refuse(MATERIALIZE_UNSUPPORTED, name));
            }
            fields.push(MaterializedField {
                key,
                capability: String::new(),
                provenance: PROVENANCE_AUTHORED,
                value: None,
            });
            continue;
        }
        let Some(value) = lookup(document, name) else {
            continue; // an optional field that is left out: not declared
        };
        let ShapeType::DeclaredList { elements, .. } = &shape.shape_type else {
            fields.push(make(vec![Seg::Field(name.clone())], name, value)?);
            continue;
        };
        let Value::Seq(items) = &value.value else {
            return Err(refuse(MATERIALIZE_NOT_FLAT, name));
        };
        if items.is_empty() {
            return Err(refuse(MATERIALIZE_EMPTY_LIST, name));
        }
        for rec in items {
            let Ok((case, id)) = identify(rec, elements, a) else {
                return Err(refuse(MATERIALIZE_INVALID_DOCUMENT, name));
            };
            for (cf, _) in &case.fields {
                let Some(v) = lookup(rec, cf) else { continue };
                fields.push(make(
                    vec![
                        Seg::Field(name.clone()),
                        Seg::Item(id.clone()),
                        Seg::Field(cf.clone()),
                    ],
                    name,
                    v,
                )?);
            }
        }
    }
    if let Some(drop) = drop {
        fields.retain(|f| !drop(&f.key));
    }
    fields.sort_by(|x, y| x.key.cmp(&y.key));
    // the key set the object must be complete against is derived from the schema and the authored document, not from the fields that were built
    let expected_keys = expected_keyed_keys(declared, &authored, &marked, a);
    let built: Vec<String> = fields.iter().map(|f| f.key.clone()).collect();
    if let Some(k) = first_difference(&expected_keys, &built) {
        return Err(refuse(MATERIALIZE_INCOMPLETE, &k));
    }
    for key in capabilities.keys() {
        if expected_keys.binary_search(key).is_err() {
            return Err(refuse(MATERIALIZE_CAPABILITY_UNDECLARED, key));
        }
    }
    for f in &mut fields {
        match capabilities.get(&f.key) {
            None => return Err(refuse(MATERIALIZE_CAPABILITY_MISSING, &f.key)),
            Some(c) if !CAPABILITIES.contains(&c.as_str()) => {
                return Err(refuse(MATERIALIZE_CAPABILITY_UNKNOWN, &f.key))
            }
            Some(c) => f.capability.clone_from(c),
        }
    }
    let bytes = canonical_bytes(&projection(&fields))
        .map_err(|CanonicalError { reason }| refuse(reason, ""))?;
    Ok(Materialized {
        fields,
        expected_keys,
        projection_json: String::from_utf8_lossy(&bytes).into_owned(),
        output_digest: canonical_digest(&bytes),
    })
}

/// The key set a materialization of `authored` must hold, in byte order, from the schema fields, the authored document (marker removed) and the marked
/// names. It reads neither the defaulted document nor any built field. An element it cannot place (the validation has refused those documents before this
/// runs) is left out, which the comparison then reports.
fn expected_keyed_keys(
    declared: &[(String, Shape)],
    authored: &Node,
    marked: &[String],
    a: &[String],
) -> Vec<String> {
    let mut keys: Vec<String> = Vec::new();
    let mut add = |path: Vec<Seg>| {
        if let Some(k) = logical_path(&path) {
            keys.push(k);
        }
    };
    let expected =
        |s: &Shape, written: bool| written || s.has_default || s.presence == Presence::Mandatory;
    for (name, shape) in declared {
        if marked.iter().any(|m| m == name) {
            add(vec![Seg::Field(name.clone())]);
            continue;
        }
        let v = lookup(authored, name);
        let ShapeType::DeclaredList { elements, .. } = &shape.shape_type else {
            if expected(shape, v.is_some()) {
                add(vec![Seg::Field(name.clone())]);
            }
            continue;
        };
        let Some(Node {
            value: Value::Seq(items),
            ..
        }) = v
        else {
            continue;
        };
        for rec in items {
            let Ok((case, id)) = identify(rec, elements, a) else {
                continue;
            };
            for (cf, cs) in &case.fields {
                if expected(cs, lookup(rec, cf).is_some()) {
                    add(vec![
                        Seg::Field(name.clone()),
                        Seg::Item(id.clone()),
                        Seg::Field(cf.clone()),
                    ]);
                }
            }
        }
    }
    keys.sort();
    keys.dedup();
    keys
}

/// The smallest key that is in one of the two sorted key sets and not in the other.
fn first_difference(x: &[String], y: &[String]) -> Option<String> {
    let (mut i, mut j) = (0, 0);
    while i < x.len() || j < y.len() {
        if i == x.len() {
            return Some(y[j].clone());
        }
        if j == y.len() {
            return Some(x[i].clone());
        }
        match x[i].cmp(&y[j]) {
            std::cmp::Ordering::Equal => {
                i += 1;
                j += 1;
            }
            std::cmp::Ordering::Less => return Some(x[i].clone()),
            std::cmp::Ordering::Greater => return Some(y[j].clone()),
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::access::sha256_hex;
    use crate::{compile_schema, SchemaInput};

    /// For every accepted shared case and every one of its fields: with that field removed after the build, the key set is unchanged and the check refuses
    /// with `incomplete_object` at that key (the Go peer is `TestAFieldLostAfterTheBuildIsRefusedAndTheKeySetDoesNotMoveWithIt`).
    #[test]
    fn a_field_lost_after_the_build_is_refused_and_the_key_set_does_not_move_with_it() {
        let root = std::env::var_os("CIC_FORMS_ROOT").map_or_else(
            || std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR")).join(".."),
            std::path::PathBuf::from,
        );
        let text =
            std::fs::read_to_string(root.join("testdata/p5/materialize-keyed.json")).unwrap();
        let file: serde_json::Value = serde_json::from_str(&text).unwrap();
        let a: Vec<String> = file["access_keys"]
            .as_array()
            .unwrap()
            .iter()
            .map(|s| s.as_str().unwrap().to_string())
            .collect();
        let mut checked = 0;
        for c in file["cases"].as_array().unwrap() {
            if c["expect"].get("projection").is_none() {
                continue;
            }
            let id = c["id"].as_str().unwrap();
            let schema = file["schemas"][c["schema"].as_str().unwrap()]
                .as_str()
                .unwrap();
            let compiled = compile_schema(&SchemaInput {
                bytes: schema.as_bytes(),
                sha256: &sha256_hex(schema.as_bytes()),
                grammar: file["grammar"].as_str().unwrap(),
                surface: "config_surface",
            })
            .unwrap();
            let doc = parse_poc_document(c["yaml"].as_str().unwrap()).unwrap();
            let caps: BTreeMap<String, String> = c["capabilities"]
                .as_object()
                .unwrap()
                .iter()
                .map(|(k, v)| (k.clone(), v.as_str().unwrap().to_string()))
                .collect();
            let whole =
                materialize_keyed_with(Some(&doc), &compiled.root, &a, &caps, None).unwrap();
            let want: Vec<String> = c["expect"]["expected_keys"]
                .as_array()
                .unwrap()
                .iter()
                .map(|s| s.as_str().unwrap().to_string())
                .collect();
            assert_eq!(whole.expected_keys, want, "{id}");
            for key in &whole.expected_keys {
                let drop = |k: &str| k == key;
                let e = materialize_keyed_with(Some(&doc), &compiled.root, &a, &caps, Some(&drop))
                    .unwrap_err();
                assert_eq!(
                    (e.reason, e.field.as_str()),
                    (MATERIALIZE_INCOMPLETE, key.as_str()),
                    "{id}: {key}"
                );
                checked += 1;
            }
        }
        assert_eq!(checked, 28);
    }
}
