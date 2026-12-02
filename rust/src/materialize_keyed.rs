//! Materialize a PoC document with keyed lists and authored absences (WP-4 C and D; owner decisions of 2026-12-02, `docs/wp4/wp4-owner-decisions.md` items
//! 1, 2, 4 and the object-shape decision 1b of `docs/wp4/wp4-keyed-object-shape-brief.md`). The Go peer is `go/materialize_keyed.go`, whose comment is the
//! full contract; the shared cases are `testdata/p5/materialize-keyed.json` (expectations computed by `tools/p5/materialize_keyed_cases.py`, not by this
//! crate).
//!
//! In short: the input is a [`PoCDocument`] that only [`parse_poc_document`] makes; the object is keyed by the TOP-LEVEL field name and a declared list is ONE
//! field whose value is the sequence of its records, in the byte order of the element identity path (the ADR 0006 path is the addressing language, not the
//! storage form); an optional field the document leaves out is not materialized; an explicit empty list is a field with an empty sequence; an authored
//! absence is the document-level marker `authored_absent: [name, ...]` and gives a field with the provenance `authored` and no value; the capability map is
//! keyed by the top-level name. Completeness is derived from the schema and the authored document and checked at three levels (field, element, element
//! field). The order of the checks is the one in the Go comment.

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
pub struct PoCDocument(pub(crate) Node);

/// Reads `text` as [`parse_poc`] does and keeps the result as a [`PoCDocument`].
///
/// # Errors
/// The error of `parse_poc`.
pub fn parse_poc_document(text: &str) -> Result<PoCDocument, Error> {
    parse_poc(text).map(PoCDocument)
}

/// The value of the first entry named `name` of a mapping node.
pub(crate) fn lookup<'a>(n: &'a Node, name: &str) -> Option<&'a Node> {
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
pub(crate) fn split_marker(
    doc: &Node,
    declared: &[(String, Shape)],
) -> Result<(Node, Vec<String>), MaterializeError> {
    let marker = match lookup(doc, AUTHORED_ABSENT_MARKER) {
        Some(marker) => marker,
        _ => {
            return Ok((doc.clone(), Vec::new()));
        }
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
        let shape = match declared.iter().find(|(n, _)| n == name) {
            Some((_, shape)) => shape,
            _ => {
                return Err(refuse(MATERIALIZE_ABSENT_UNKNOWN, name));
            }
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

/// Materializes a PoC document, which may hold keyed lists and authored absences, against `root`. `a` is as for [`crate::materialize_flat`]; `capabilities`
/// is keyed by the top-level field name.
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

/// [`materialize_keyed`] with a seam for the completeness proof: `drop`, when given, removes from the built fields every path it accepts (a whole field
/// `$.name`, an element `$.name[{..}]`, or one field of an element `$.name[{..}].field`), after they are built and before the completeness check, which
/// stands for a materializer that loses something. Only the tests give one.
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
    let doc = match doc {
        Some(PoCDocument(doc)) => doc,
        _ => {
            return Err(refuse(MATERIALIZE_NO_DOCUMENT, ""));
        }
    };
    let (authored, marked) = split_marker(doc, declared)?;
    let defaulted = apply_defaults(Some(&authored), root, a)
        .map_err(|_| refuse(MATERIALIZE_UNSUPPORTED, ""))?;
    let document = match defaulted.document.as_ref() {
        Some(document) => document,
        _ => {
            return Err(refuse(MATERIALIZE_INVALID_DOCUMENT, ""));
        }
    };
    let mut fields: Vec<MaterializedField> = Vec::new();
    for (name, shape) in declared {
        let path = logical_path(&vec![Seg::Field(name.clone())]).unwrap_or_default();
        if path.is_empty() {
            return Err(refuse(MATERIALIZE_UNSUPPORTED, name));
        }
        if marked.iter().any(|m| m == name) {
            fields.push(MaterializedField {
                key: name.clone(),
                capability: String::new(),
                provenance: PROVENANCE_AUTHORED,
                value: None,
            });
            continue;
        }
        let value = match lookup(document, name) {
            Some(value) => value,
            _ => {
                continue; // an optional field that is left out: not declared
            }
        };
        let elements = match &shape.shape_type {
            ShapeType::DeclaredList { elements, .. } => elements,
            _ => {
                if matches!(value.value, Value::Map(_) | Value::Seq(_)) {
                    return Err(refuse(MATERIALIZE_NOT_FLAT, name));
                }
                let provenance = if defaulted
                    .origins
                    .iter()
                    .any(|o| o.path == path && o.origin == VALUE_DEFAULT)
                {
                    PROVENANCE_SCHEMA_DEFAULT
                } else {
                    PROVENANCE_AUTHORED
                };
                fields.push(MaterializedField {
                    key: name.clone(),
                    capability: String::new(),
                    provenance,
                    value: Some(value.clone()),
                });
                continue;
            }
        };
        fields.push(MaterializedField {
            key: name.clone(),
            capability: String::new(),
            provenance: PROVENANCE_AUTHORED,
            value: Some(keyed_list_value(value, name, elements, a)?),
        });
    }
    if let Some(drop) = drop {
        fields = apply_drop(fields, declared, a, drop);
    }
    fields.sort_by(|x, y| x.key.cmp(&y.key));
    // what the object must be complete against is derived from the schema and the authored document, not from the fields that were built
    let expected_paths = expected_keyed_paths(declared, &authored, &marked, a);
    if let Some(k) = first_difference(&expected_paths, &built_keyed_paths(&fields, declared, a)) {
        return Err(refuse(MATERIALIZE_INCOMPLETE, &k));
    }
    let expected_keys: Vec<String> = fields.iter().map(|f| f.key.clone()).collect();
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
        expected_paths,
        projection_json: String::from_utf8_lossy(&bytes).into_owned(),
        output_digest: canonical_digest(&bytes),
    })
}

/// The value of a declared list field: the records, in the byte order of their identity path. Every field a record holds must be a scalar.
fn keyed_list_value(
    value: &Node,
    name: &str,
    els: &crate::listitem::Elements,
    a: &[String],
) -> Result<Node, MaterializeError> {
    let items = match &value.value {
        Value::Seq(items) => items,
        _ => {
            return Err(refuse(MATERIALIZE_NOT_FLAT, name));
        }
    };
    let mut keyed: Vec<(String, &Node)> = Vec::with_capacity(items.len());
    for rec in items {
        let id = match identify(rec, els, a) {
            Ok((_, id)) => id,
            _ => {
                return Err(refuse(MATERIALIZE_INVALID_DOCUMENT, name));
            }
        };
        let path =
            logical_path(&vec![Seg::Field(name.to_string()), Seg::Item(id)]).unwrap_or_default();
        if path.is_empty() {
            return Err(refuse(MATERIALIZE_UNSUPPORTED, name));
        }
        if let Value::Map(entries) = &rec.value {
            if entries
                .iter()
                .any(|e| matches!(e.value.value, Value::Map(_) | Value::Seq(_)))
            {
                return Err(refuse(MATERIALIZE_NOT_FLAT, name));
            }
        }
        keyed.push((path, rec));
    }
    keyed.sort_by(|x, y| x.0.cmp(&y.0));
    Ok(Node::new(Value::Seq(
        keyed.into_iter().map(|(_, r)| r.clone()).collect(),
    )))
}

/// The ADR 0006 path of the element `id` of the list `name`, and of its field `field` when one is given.
pub(crate) fn element_path(
    name: &str,
    id: &[crate::listitem::KeyComp],
    field: Option<&str>,
) -> String {
    let mut p = vec![Seg::Field(name.to_string()), Seg::Item(id.to_vec())];
    if let Some(f) = field {
        p.push(Seg::Field(f.to_string()));
    }
    logical_path(&p).unwrap_or_default()
}

/// The test seam: removes what `drop` accepts from the built fields (see [`materialize_keyed_with`]).
fn apply_drop(
    fields: Vec<MaterializedField>,
    declared: &[(String, Shape)],
    a: &[String],
    drop: &dyn Fn(&str) -> bool,
) -> Vec<MaterializedField> {
    let mut out = Vec::new();
    for mut f in fields {
        if drop(&logical_path(&vec![Seg::Field(f.key.clone())]).unwrap_or_default()) {
            continue;
        }
        let els = declared
            .iter()
            .find(|(n, _)| *n == f.key)
            .and_then(|(_, s)| match &s.shape_type {
                ShapeType::DeclaredList { elements, .. } => Some(elements),
                _ => None,
            });
        if let (
            Some(els),
            Some(Node {
                value: Value::Seq(items),
                ..
            }),
        ) = (els, f.value.as_mut())
        {
            let mut kept_items = Vec::new();
            for rec in items.iter() {
                let id = match identify(rec, els, a) {
                    Ok((_, id)) => id,
                    _ => {
                        kept_items.push(rec.clone());
                        continue;
                    }
                };
                if drop(&element_path(&f.key, &id, None)) {
                    continue;
                }
                let mut kept = rec.clone();
                if let Value::Map(entries) = &mut kept.value {
                    entries.retain(|e| !drop(&element_path(&f.key, &id, Some(&e.key))));
                }
                kept_items.push(kept);
            }
            *items = kept_items;
        }
        out.push(f);
    }
    out
}

/// Walks the built fields as [`expected_keyed_paths`] walks the authored document: every field, every element of a list, every field of an element, as ADR 0006
/// path texts in byte order. A record that has no identity (a key component was lost) is a path no expectation holds, and it is written so that it sorts
/// after every real element path, so the comparison reports the element the expectation has and the built list does not.
fn built_keyed_paths(
    fields: &[MaterializedField],
    declared: &[(String, Shape)],
    a: &[String],
) -> Vec<String> {
    let mut paths: Vec<String> = Vec::new();
    for f in fields {
        let top = logical_path(&vec![Seg::Field(f.key.clone())]).unwrap_or_default();
        paths.push(top.clone());
        let els = declared
            .iter()
            .find(|(n, _)| *n == f.key)
            .and_then(|(_, s)| match &s.shape_type {
                ShapeType::DeclaredList { elements, .. } => Some(elements),
                _ => None,
            });
        let (els, items) = match (els, f.value.as_ref()) {
            (
                Some(els),
                Some(Node {
                    value: Value::Seq(items),
                    ..
                }),
            ) => (els, items),
            _ => {
                continue;
            }
        };
        for (n, rec) in items.iter().enumerate() {
            let id = match identify(rec, els, a) {
                Ok((_, id)) => id,
                _ => {
                    paths.push(format!("{top}[~unidentified:{n}]"));
                    continue;
                }
            };
            paths.push(element_path(&f.key, &id, None));
            if let Value::Map(entries) = &rec.value {
                for e in entries {
                    paths.push(element_path(&f.key, &id, Some(&e.key)));
                }
            }
        }
    }
    paths.sort();
    paths.dedup();
    paths
}

/// What a materialization of `authored` must hold, as ADR 0006 path texts in byte order, from the schema fields, the authored document (marker removed) and
/// the marked names: every top-level field that is written, has a schema default, is mandatory or is marked; every element of every written list; and every
/// field of an element that is written, has a schema default or is mandatory. It reads neither the defaulted document nor any built field. An element it
/// cannot place (the validation has refused those documents before this runs) is left out, which the comparison then reports.
fn expected_keyed_paths(
    declared: &[(String, Shape)],
    authored: &Node,
    marked: &[String],
    a: &[String],
) -> Vec<String> {
    let mut paths: Vec<String> = Vec::new();
    let expected =
        |s: &Shape, written: bool| written || s.has_default || s.presence == Presence::Mandatory;
    for (name, shape) in declared {
        let top = logical_path(&vec![Seg::Field(name.clone())]).unwrap_or_default();
        if marked.iter().any(|m| m == name) {
            paths.push(top);
            continue;
        }
        let v = lookup(authored, name);
        let elements = match &shape.shape_type {
            ShapeType::DeclaredList { elements, .. } => elements,
            _ => {
                if expected(shape, v.is_some()) {
                    paths.push(top);
                }
                continue;
            }
        };
        let items = match v {
            Some(Node {
                value: Value::Seq(items),
                ..
            }) => items,
            _ => {
                continue;
            }
        };
        paths.push(top);
        for rec in items {
            let (case, id) = match identify(rec, elements, a) {
                Ok((case, id)) => (case, id),
                _ => {
                    continue;
                }
            };
            paths.push(element_path(name, &id, None));
            for (cf, cs) in &case.fields {
                if expected(cs, lookup(rec, cf).is_some()) {
                    paths.push(element_path(name, &id, Some(cf)));
                }
            }
        }
    }
    paths.sort();
    paths.dedup();
    paths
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

    /// For every accepted shared case and every expected path (a field, an element of a list, a field of an element): with that one thing removed after the
    /// build, the expected paths are unchanged and the check refuses with `incomplete_object` at that path; a removed key component leaves a record with no
    /// identity and is reported at the element (the Go peer is `TestAThingLostAfterTheBuildIsRefusedAtThatPathAndTheExpectationDoesNotMoveWithIt`).
    #[test]
    fn a_thing_lost_after_the_build_is_refused_at_that_path_and_the_expectation_does_not_move_with_it(
    ) {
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
        let mut checked: BTreeMap<&str, usize> = BTreeMap::new();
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
            let want_keys: Vec<String> = c["expect"]["expected_keys"]
                .as_array()
                .unwrap()
                .iter()
                .map(|s| s.as_str().unwrap().to_string())
                .collect();
            assert_eq!(whole.expected_keys, want_keys, "{id}");
            for path in &whole.expected_paths {
                let drop = |p: &str| p == path;
                let e = materialize_keyed_with(Some(&doc), &compiled.root, &a, &caps, Some(&drop))
                    .unwrap_err();
                let (level, want) = if path.ends_with("}]") {
                    ("element", path.clone())
                } else if let Some(at) = path.rfind("}].") {
                    if path.ends_with(".to") {
                        ("element key", path[..at + 2].to_string())
                    } else {
                        ("element field", path.clone())
                    }
                } else {
                    ("field", path.clone())
                };
                assert_eq!(
                    (e.reason, e.field.as_str()),
                    (MATERIALIZE_INCOMPLETE, want.as_str()),
                    "{id}: {level} {path}"
                );
                *checked.entry(level).or_default() += 1;
            }
        }
        assert_eq!(
            checked,
            BTreeMap::from([
                ("element", 6),
                ("element field", 8),
                ("element key", 6),
                ("field", 21)
            ])
        );
    }
}
