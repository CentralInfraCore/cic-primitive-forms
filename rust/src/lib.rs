//! Schema-driven processing of CIC primitive documents: the P1 vertical slice.
//!
//! Supported subset (see `docs/P1-SUPPORTED-SUBSET.md`): [`parse`] reads a single
//! YAML document into a [`Node`] tree with source positions, [`recognize`] applies
//! the ADR 0001 rule and the position validation of ADR 0003/0007 at the
//! positions of a synthetic [`Position`] schema, [`validate`] checks presence, nullability, type and
//! `min_items` against a [`Shape`], and [`emit`] writes a
//! deterministic block-style YAML text. Nothing here modifies its input.
//!
//! The expanded-form key set `A` is never hardcoded: the caller passes it in.

pub mod access;
pub mod canonical;
pub mod composed;
pub mod defaults;
pub mod diff;
pub mod diffread;
pub mod digest_mapping;
pub mod editscalar;
pub mod emit;
pub mod error;
pub mod expand;
pub mod listitem;
pub mod materialize;
pub mod materialize_keyed;
pub mod node;
pub mod normalize;
pub mod numeric_profile;
pub mod parse;
pub mod patch;
pub mod pathtext;
pub mod policy;
pub mod policyresolution;
pub mod receipt;
mod receipt_keyed;
pub mod recognize;
pub mod resolve;
pub(crate) mod role;
pub mod schema;
pub mod schema_identity;
pub mod sourcespan;
pub mod validate;

pub use access::{
    bind_grammar, is_cert_pattern, pinned_grammar_version, read_mode, read_rule, sha256_hex,
    write_mode, Grammar, Mode, Rule, INHERIT_SYMBOL, SUPPORTED_GRAMMARS,
};
pub use canonical::{
    canonical_bytes, canonical_digest, CanonicalError, CANONICAL_DUPLICATE_KEY,
    CANONICAL_UNSUPPORTED_VALUE,
};
pub use composed::{normalize_with_policy, PolicyNormalization};
pub use defaults::{apply_defaults, Defaulted, ValueOrigin, VALUE_AUTHORED, VALUE_DEFAULT};
pub use diff::{
    diff, DeclChange, DiffContext, DiffEvent, DiffResult, DiffView, EventKind, RepresentationChange,
};
pub use diffread::{read_diff, read_diff_version, CanonicalDiff, DiffReadError};
pub use digest_mapping::{
    map_release, receipt_digest_of, DigestMapping, MappingError, MAPPING_ARTIFACT_ABSENT,
    MAPPING_ARTIFACT_DUPLICATE, MAPPING_BASE64_LENGTH, MAPPING_BASE64_NOT_CANONICAL,
    MAPPING_BASE64_SHAPE, MAPPING_DIGEST_FORM, MAPPING_ENVELOPE_NOT_3, MAPPING_FIELD_MISSING,
    MAPPING_FIELD_TYPE, MAPPING_PROVENANCE_ARTIFACTS_DISAGREE, MAPPING_RECORD_PIN_DISAGREE,
};
pub use editscalar::{edit_parsed, edit_scalar, EditResult};
pub use emit::emit;
pub use error::{Error, Location, Phase, SchemaProblem, Violation};
pub use expand::{
    collapse, collapse_position, expand, expand_position, Context, DocOrigin, Origin, Provenance,
    BASIS_BINDING, ORIGIN_ATTESTATION_MISMATCH,
};
pub use listitem::{path_of, Case, Elements, KeyComp, KeyValue, Step};
pub use materialize::{
    materialize_flat, MaterializeError, Materialized, MaterializedField,
    MATERIALIZE_CAPABILITY_MISSING, MATERIALIZE_CAPABILITY_UNDECLARED,
    MATERIALIZE_CAPABILITY_UNKNOWN, MATERIALIZE_INVALID_DOCUMENT, MATERIALIZE_NOT_FLAT,
    MATERIALIZE_NO_DOCUMENT, MATERIALIZE_OMITTED_OPTIONAL, MATERIALIZE_SET,
    MATERIALIZE_UNSUPPORTED,
};
pub use materialize_keyed::{
    materialize_keyed, parse_poc_document, PoCDocument, AUTHORED_ABSENT_MARKER,
    MATERIALIZE_ABSENT_AND_VALUE, MATERIALIZE_ABSENT_DEFAULTED, MATERIALIZE_ABSENT_DUPLICATE,
    MATERIALIZE_ABSENT_MANDATORY, MATERIALIZE_ABSENT_SYNTAX, MATERIALIZE_ABSENT_UNKNOWN,
    MATERIALIZE_INCOMPLETE, MATERIALIZE_RESERVED_NAME,
};
pub use node::{Entry, Node, Pos, Value};
pub use normalize::{denormalize, normalize, renormalize, NormalizationResult};
pub use numeric_profile::{
    check_numeric_profile, numeric_profile_token, NUMERIC_PROFILE_CODE, NUMERIC_PROFILE_LIMIT,
    NUMERIC_PROFILE_POC,
};
pub use parse::{parse, parse_poc, parse_with, Limits};
pub use patch::{
    patch, PatchDiff, PatchEvent, PatchResult, PatchSpan, PATCH_CONFLICT, PATCH_CONTEXT_MISMATCH,
    PATCH_DUPLICATE_TARGET, PATCH_TARGET_ABSENT, PATCH_UNSUPPORTED_EVENT,
};
pub use pathtext::{format_path, parse_path, resolve_path, PathError, PathSeg, Resolved};
pub use policy::{read_policy_surface, PolicyRule, PolicySurface, SurfaceRule};
pub use policyresolution::{resolve_policy, PolicyEntry, PolicyResolution};
pub use receipt::{
    receipt_flat_fixture, EngineIdentity, FlatReceipt, ReceiptError, ReleaseFixture,
    RECEIPT_ENGINE_FIELD, RECEIPT_PATH_NOT_ONE_SEGMENT, RECEIPT_RELEASE_FIELD,
    RECEIPT_SCHEMA_VERSION_EMPTY,
};
pub use receipt_keyed::{
    receipt_keyed_fixture, verify_keyed_receipt, ElementEvidence, EvidenceEntry, KeyedReceipt,
    KeyedReceiptError, EVIDENCE_DIGEST, EVIDENCE_EXTRA, EVIDENCE_MISSING, EVIDENCE_OBJECT,
    EVIDENCE_ORDER, EVIDENCE_RECEIPT, EVIDENCE_RECEIPT_OBJECT, EVIDENCE_VALUE,
};
pub use recognize::{recognize, Class, Outcome, Position};
pub use resolve::{
    resolve_rule, Carrier, EffectiveRule, ObjectPolicy, PolicyGraph, PolicyObject, RuleKind,
    LAYER_FIELD, LAYER_FIELD_INHERITED, LAYER_NONE, LAYER_OBJECT_DEFAULT, LAYER_POLICY_INHERITED,
    LAYER_SURFACE_RULE, LAYER_SYSTEM, REASON_CONTEXT_INCOMPLETE, REASON_POLICY_CONTEXT_UNKNOWN,
    REASON_RESET_NO_LOCAL_RULE, REASON_UNKNOWN_OPERATION,
};
pub use schema::{compile_schema, CompiledSchema, SchemaInput};
pub use schema_identity::{
    bind_schema_identity, schema_digest, schema_identity, schema_name, IdentityFailure,
    SchemaIdentity, SchemaIdentityError, SCHEMA_INVALID_IDENTITY, SCHEMA_SOURCE_BINDING,
};
pub use sourcespan::{source_span, SourceSpan, SpanStyle};
pub use validate::{validate, DefaultValue, Presence, ScalarType, Shape, ShapeType, Validation};
