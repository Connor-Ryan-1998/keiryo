use monitoring_agent::logquery::{Condition, Newest, matches, validate};
use serde_json::json;

fn cond(field: &str, op: &str, value: serde_json::Value) -> Condition {
    serde_json::from_value(json!({"field": field, "op": op, "value": value})).unwrap()
}

#[test]
fn matches_traefik_5xx() {
    let c = [cond("DownstreamStatus", "ge", json!(500))];
    assert!(matches(
        r#"{"DownstreamStatus":502,"RouterName":"erp@docker"}"#,
        &c
    ));
    assert!(!matches(
        r#"{"DownstreamStatus":200,"RouterName":"erp@docker"}"#,
        &c
    ));
}

#[test]
fn matches_nested_path() {
    let c = [
        cond("action", "eq", json!("login_failed")),
        cond("context.username", "eq", json!("alice")),
    ];
    let line = r#"{"context":{"username":"alice"},"action":"login_failed"}"#;
    assert!(matches(line, &c));
    assert!(!matches(
        r#"{"context":{"username":"bob"},"action":"login_failed"}"#,
        &c
    ));
}

#[test]
fn matches_rejects_non_json_and_partial_json() {
    let c = [cond("DownstreamStatus", "ge", json!(500))];
    for line in [
        r#"time="2026-12-05" level=info msg=x"#,
        r#"{"DownstreamStatus":50"#,
        "[1,2]",
        "",
    ] {
        assert!(!matches(line, &c), "{line}");
        assert!(matches(line, &[]), "{line}");
    }
}

#[test]
fn numeric_ops_never_match_strings() {
    assert!(!matches(
        r#"{"Duration":"3000000000"}"#,
        &[cond("Duration", "gt", json!(2000000000))]
    ));
    assert!(!matches(
        r#"{"DownstreamStatus":"500"}"#,
        &[cond("DownstreamStatus", "eq", json!(500))]
    ));
}

#[test]
fn ne_and_ordering_ops() {
    let line = r#"{"n":5,"s":"x"}"#;
    assert!(matches(line, &[cond("n", "lt", json!(6))]));
    assert!(matches(line, &[cond("n", "le", json!(5))]));
    assert!(!matches(line, &[cond("n", "gt", json!(5))]));
    assert!(matches(line, &[cond("s", "ne", json!("y"))]));
    assert!(!matches(line, &[cond("missing", "ne", json!("y"))]));
}

#[test]
fn validate_rejects_bad_conditions() {
    let ok = cond("a", "eq", json!("x"));
    assert!(validate(std::slice::from_ref(&ok)).is_ok());
    let nine = vec![ok; 9];
    assert!(validate(&nine).is_err());
    for bad in [
        cond("a.b.c.d.e", "eq", json!("x")),
        cond("a-b", "eq", json!("x")),
        cond("", "eq", json!("x")),
        cond("a", "eq", json!("x".repeat(257))),
        cond("a", "gt", json!("5")),
        cond("a", "eq", json!(null)),
        cond("a", "eq", json!(true)),
    ] {
        assert!(validate(std::slice::from_ref(&bad)).is_err(), "{bad:?}");
    }
    assert!(
        serde_json::from_value::<Condition>(json!({"field":"a","op":"contains","value":"x"}))
            .is_err()
    );
}

#[test]
fn newest_keeps_latest_lines() {
    let mut n = Newest::new(2, 1000);
    for l in ["a\n", "b\n", "c\n"] {
        n.push(l);
    }
    assert_eq!(n.finish(), ("b\nc\n".into(), true));
}

#[test]
fn newest_respects_byte_cap() {
    let mut n = Newest::new(10, 4);
    n.push("aa\n");
    n.push("bb\n");
    assert_eq!(n.finish(), ("bb\n".into(), true));
}

#[test]
fn newest_drops_line_larger_than_byte_cap() {
    let mut n = Newest::new(10, 4);
    n.push("toolong\n");
    assert_eq!(n.finish(), (String::new(), true));
}

#[test]
fn newest_not_truncated_when_all_fit() {
    let mut n = Newest::new(10, 100);
    n.push("a\n");
    assert_eq!(n.finish(), ("a\n".into(), false));
}
