#!/usr/bin/env python3
"""Writes testdata/p5/materialize-keyed.json, the shared cases of the keyed materialization (WP-4 C and D, docs/wp4/wp4-authored-absent-decision.md).

Like tools/p5/materialize_cases.py, the expected keys, projection and digest of an accepted case are computed HERE, from the fields the case lists, with
Python's own JSON writer and hashlib, and the canonical paths are written out by hand with a path quoter of this file: a reader of the form that has never
seen the Go or the Rust code. A refused case lists the reason and the field both languages must give; a parse_refused case must not read under ParsePoC.

    python3 tools/p5/materialize_keyed_cases.py --write     rewrite the file
    python3 tools/p5/materialize_keyed_cases.py             check that the file is the one this script writes (exit 1 when not)
"""
import hashlib
import json
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = ROOT / "testdata" / "p5" / "materialize-keyed.json"
DEFAULTS = json.loads((ROOT / "testdata" / "p1" / "defaults.json").read_text())
HEAD = DEFAULTS["cases"][0]["schema"].split("    nodes:\n")[0] + "    nodes:\n"

TYPE = "      - name: type\n        shape_type: scalar\n        scalar_type: string\n        mandatory: true\n"
NOTE = "      - name: note\n        shape_type: scalar\n        scalar_type: string\n        optional: true\n"
LABEL = "      - name: label\n        shape_type: scalar\n        scalar_type: string\n        optional: true\n        default: x\n"
ROUTES = (
    "      - name: routes\n        shape_type: collection\n        collection_variant: list\n        optional: true\n        item_fields:\n"
    "          - name: to\n            shape_type: scalar\n            scalar_type: string\n            role: key\n"
    "          - name: via\n            shape_type: scalar\n            scalar_type: string\n            optional: true\n"
    "          - name: metric\n            shape_type: scalar\n            scalar_type: integer\n            optional: true\n            default: 100\n"
)
RESERVED = "      - name: authored_absent\n        shape_type: scalar\n        scalar_type: string\n        optional: true\n"
TAGS_SET = "      - name: tags\n        shape_type: collection\n        collection_variant: set\n        item_scalar_type: string\n        optional: true\n"
IP = (
    "      - name: ip\n        shape_type: composite\n        optional: true\n        fields:\n"
    "          - name: gateway\n            shape_type: scalar\n            scalar_type: string\n            mandatory: true\n"
)
SCHEMAS = {
    "keyed": HEAD + TYPE + NOTE + LABEL + ROUTES,
    "reserved": HEAD + TYPE + RESERVED,
    "with-set": HEAD + TYPE + TAGS_SET,
    "nested": HEAD + TYPE + IP,
}


def q(s):
    """A string as ADR 0006 writes it in a path: double quotes, a backslash before a double quote and before a backslash."""
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"') + '"'


def eid(to):
    """The ADR 0006 identity path of the element of `routes` that has the key `to`: the order the elements of the list value are in."""
    return "$.routes[{to=" + q(to) + "}]"


def caps(*names, **over):
    """The capability map of the given top-level field names (all implemented), with ``over`` added or overriding."""
    c = {k: "implemented" for k in names}
    c.update(over)
    return c


def f(key, prov, value):
    """An expected field of the projection: the top-level key, the provenance and the value."""
    return {"key": key, "capability": "implemented", "provenance": prov, "value": value}


def absent(key):
    """An authored absence: the provenance authored and no value member at all."""
    return {"key": key, "capability": "implemented", "provenance": "authored"}


def routes(*records):
    """The value of the `routes` field: the records, in the byte order of their identity path (the author's order does not matter)."""
    return sorted(records, key=lambda r: eid(r["to"]).encode("utf-8"))


def ok(id, yaml, capabilities, fields, schema="keyed"):
    """An accepted case: the materialization must give exactly ``fields``."""
    return {"id": id, "schema": schema, "yaml": yaml, "capabilities": capabilities, "fields": fields}


def no(id, yaml, capabilities, reason, field, schema="keyed"):
    """A refused case: both languages must refuse with ``reason`` for ``field``."""
    return {"id": id, "schema": schema, "yaml": yaml, "capabilities": capabilities, "refused": [reason, field]}


def parse_no(id, yaml):
    """A case the PoC numeric profile refuses at the token, before any materialization."""
    return {"id": id, "schema": "keyed", "yaml": yaml, "capabilities": {}, "parse_refused": True}


TWO = "type: t\nroutes:\n  - to: 10.0.0.0/8\n    via: g\n  - to: 192.168.0.0/16\n"
TWO_REV = "type: t\nroutes:\n  - to: 192.168.0.0/16\n  - to: 10.0.0.0/8\n    via: g\n"
TWO_VALUE = routes({"to": "10.0.0.0/8", "via": "g", "metric": 100}, {"to": "192.168.0.0/16", "metric": 100})
TWO_FIELDS = [f("label", "schema_default", "x"), f("routes", "authored", TWO_VALUE), f("type", "authored", "t")]
MIN = ("label", "type")

CASES = [
    ok("keyed.minimal-omits-the-optional-fields-with-no-default", "type: t\n", caps(*MIN),
       [f("label", "schema_default", "x"), f("type", "authored", "t")]),
    ok("keyed.list-two-elements", TWO, caps("label", "routes", "type"), TWO_FIELDS),
    ok("keyed.list-element-order-does-not-matter", TWO_REV, caps("label", "routes", "type"), TWO_FIELDS),
    ok("keyed.authored-absent-is-present-without-a-value", "type: t\nauthored_absent:\n  - note\n  - routes\n", caps("label", "note", "routes", "type"),
       [f("label", "schema_default", "x"), absent("note"), absent("routes"), f("type", "authored", "t")]),
    ok("keyed.explicit-empty-list-is-a-field-with-no-elements", "type: t\nroutes: []\n", caps("label", "routes", "type"),
       [f("label", "schema_default", "x"), f("routes", "authored", []), f("type", "authored", "t")]),
    ok("keyed.written-equal-to-default-is-authored", "type: t\nlabel: x\nroutes:\n  - to: a\n    metric: 100\n", caps("label", "routes", "type"),
       [f("label", "authored", "x"), f("routes", "authored", routes({"to": "a", "metric": 100})), f("type", "authored", "t")]),
    ok("keyed.key-with-a-quote-and-a-backslash", "type: t\nroutes:\n  - to: 'a\"b\\c'\n", caps("label", "routes", "type"),
       [f("label", "schema_default", "x"), f("routes", "authored", routes({"to": 'a"b\\c', "metric": 100})), f("type", "authored", "t")]),
    no("refused.authored-absent-mandatory-field", "type: t\nauthored_absent:\n  - type\n", caps(*MIN), "authored_absent_mandatory", "type"),
    no("refused.authored-absent-unknown-field", "type: t\nauthored_absent:\n  - zzz\n", caps(*MIN), "authored_absent_unknown", "zzz"),
    no("refused.authored-absent-nested-name-is-unknown", "type: t\nauthored_absent:\n  - routes.via\n", caps(*MIN), "authored_absent_unknown", "routes.via"),
    no("refused.authored-absent-duplicate", "type: t\nauthored_absent:\n  - note\n  - note\n", caps(*MIN), "authored_absent_duplicate", "note"),
    no("refused.authored-absent-defaulted-field", "type: t\nauthored_absent:\n  - label\n", caps(*MIN), "authored_absent_defaulted", "label"),
    no("refused.authored-absent-and-value", "type: t\nnote: n\nauthored_absent:\n  - note\n", caps(*MIN), "authored_absent_and_value", "note"),
    no("refused.authored-absent-not-a-sequence", "type: t\nauthored_absent: note\n", caps(*MIN), "authored_absent_syntax", ""),
    no("refused.authored-absent-empty-sequence", "type: t\nauthored_absent: []\n", caps(*MIN), "authored_absent_syntax", ""),
    no("refused.authored-absent-item-not-a-string", "type: t\nauthored_absent:\n  - 1\n", caps(*MIN), "authored_absent_syntax", ""),
    no("refused.authored-absent-mapping", "type: t\nauthored_absent:\n  note: true\n", caps(*MIN), "authored_absent_syntax", ""),
    no("refused.schema-declares-the-reserved-name", "type: t\n", caps("type"), "reserved_name", "authored_absent", schema="reserved"),
    no("refused.duplicate-element-identity", "type: t\nroutes:\n  - to: a\n  - to: a\n", caps(*MIN), "invalid_document", ""),
    no("refused.element-without-its-key", "type: t\nroutes:\n  - via: g\n", caps(*MIN), "invalid_document", ""),
    no("refused.plain-set-schema", "type: t\n", caps("type"), "set", "tags", schema="with-set"),
    no("refused.composite-schema", "type: t\n", caps("type"), "not_flat", "ip", schema="nested"),
    no("refused.capability-missing-for-a-list-field", "type: t\nroutes:\n  - to: a\n", caps("label", "type"), "capability_missing", "routes"),
    no("refused.capability-for-a-field-that-is-not-materialized", "type: t\n", caps(*MIN, note="implemented"), "capability_undeclared", "note"),
    no("refused.capability-unknown-spelling", "type: t\n", caps("label", type="Implemented"), "capability_unknown", "type"),
    parse_no("refused.numeric-profile-plus-sign-is-refused-at-the-token", "type: t\nroutes:\n  - to: a\n    metric: +5\n"),
    parse_no("refused.numeric-profile-beyond-2-53", "type: t\nroutes:\n  - to: a\n    metric: 9007199254740992\n"),
]


def build():
    """The whole content of testdata/p5/materialize-keyed.json: each accepted case with its expected keys, canonical projection and digest."""
    cases = []
    for c in CASES:
        c = dict(c)
        if "fields" in c:
            fields = sorted(c.pop("fields"), key=lambda x: x["key"].encode("utf-8"))
            raw = json.dumps({"fields": fields}, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
            for ch, esc in (("<", "\\u003c"), (">", "\\u003e"), ("&", "\\u0026"), (" ", "\\u2028"), (" ", "\\u2029")):
                raw = raw.replace(ch, esc)
            c["expect"] = {
                "expected_keys": [x["key"] for x in fields],
                "projection": raw,
                "output_digest": "sha256:" + hashlib.sha256(raw.encode()).hexdigest(),
            }
        elif "refused" in c:
            c["expect"] = {"refused": c.pop("refused")}
        else:
            c["expect"] = {"parse_refused": c.pop("parse_refused")}
        cases.append(c)
    return {"grammar": DEFAULTS["grammar"], "access_keys": DEFAULTS["access_keys"], "schemas": SCHEMAS, "cases": cases}


def main():
    """With ``--write`` rewrite the file; otherwise return 1 if the checked-in file differs from ``build()``."""
    text = json.dumps(build(), indent=1, ensure_ascii=False) + "\n"
    if "--write" in sys.argv:
        OUT.write_text(text)
        return 0
    if not OUT.exists() or OUT.read_text() != text:
        print("testdata/p5/materialize-keyed.json is not what tools/p5/materialize_keyed_cases.py writes", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
