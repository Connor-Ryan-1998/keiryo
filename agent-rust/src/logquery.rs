//! Generic JSON field filters for hub-requested log queries.
//!
//! Conditions arrive from the hub and are untrusted: `validate` bounds them
//! before any log line is read. The agent knows nothing about Traefik or
//! Authentik; presets live in hub configuration.
use crate::Result;
use anyhow::ensure;
use serde::Deserialize;
use serde_json::Value;
use std::collections::VecDeque;

const MAX_CONDITIONS: usize = 8;
const MAX_VALUE_BYTES: usize = 256;
const MAX_SEGMENTS: usize = 4;
const MAX_SEGMENT_BYTES: usize = 64;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Op {
    Eq,
    Ne,
    Gt,
    Ge,
    Lt,
    Le,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Condition {
    pub field: String,
    pub op: Op,
    pub value: Value,
}

fn valid_field(field: &str) -> bool {
    let segments: Vec<&str> = field.split('.').collect();
    segments.len() <= MAX_SEGMENTS
        && segments.iter().all(|s| {
            !s.is_empty()
                && s.len() <= MAX_SEGMENT_BYTES
                && s.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_')
        })
}

pub fn validate(conds: &[Condition]) -> Result<()> {
    ensure!(conds.len() <= MAX_CONDITIONS, "too many log conditions");
    for c in conds {
        ensure!(valid_field(&c.field), "invalid log condition field");
        match &c.value {
            Value::String(s) => {
                ensure!(s.len() <= MAX_VALUE_BYTES, "log condition value too long");
                ensure!(
                    matches!(c.op, Op::Eq | Op::Ne),
                    "ordered log conditions require a number"
                );
            }
            Value::Number(n) => {
                ensure!(
                    n.as_f64().is_some_and(f64::is_finite),
                    "log condition value must be finite"
                )
            }
            _ => anyhow::bail!("log condition value must be a string or number"),
        }
    }
    Ok(())
}

fn lookup<'a>(mut v: &'a Value, field: &str) -> Option<&'a Value> {
    for segment in field.split('.') {
        v = v.as_object()?.get(segment)?;
    }
    Some(v)
}

fn holds(actual: &Value, c: &Condition) -> bool {
    match (actual, &c.value) {
        (Value::Number(a), Value::Number(b)) => {
            let (Some(a), Some(b)) = (a.as_f64(), b.as_f64()) else {
                return false;
            };
            match c.op {
                Op::Eq => a == b,
                Op::Ne => a != b,
                Op::Gt => a > b,
                Op::Ge => a >= b,
                Op::Lt => a < b,
                Op::Le => a <= b,
            }
        }
        (Value::String(a), Value::String(b)) => match c.op {
            Op::Eq => a == b,
            Op::Ne => a != b,
            _ => false,
        },
        _ => false,
    }
}

/// `line` is the log payload without Docker's timestamp prefix. Empty
/// conditions match every line; otherwise the line must be a JSON object
/// containing every field with a value of the condition's type.
pub fn matches(line: &str, conds: &[Condition]) -> bool {
    if conds.is_empty() {
        return true;
    }
    let trimmed = line.trim_end();
    if !trimmed.starts_with('{') {
        return false;
    }
    let Ok(v) = serde_json::from_str::<Value>(trimmed) else {
        return false;
    };
    conds
        .iter()
        .all(|c| lookup(&v, &c.field).is_some_and(|a| holds(a, c)))
}

/// Keeps the newest lines within a line and byte budget.
pub struct Newest {
    lines: usize,
    bytes: usize,
    used: usize,
    kept: VecDeque<String>,
    truncated: bool,
}

impl Newest {
    pub fn new(lines: usize, bytes: usize) -> Self {
        Self {
            lines,
            bytes,
            used: 0,
            kept: VecDeque::new(),
            truncated: false,
        }
    }
    pub fn push(&mut self, line: &str) {
        if line.len() > self.bytes || self.lines == 0 {
            self.truncated = true;
            return;
        }
        self.used += line.len();
        self.kept.push_back(line.into());
        while self.kept.len() > self.lines || self.used > self.bytes {
            if let Some(old) = self.kept.pop_front() {
                self.used -= old.len();
            }
            self.truncated = true;
        }
    }
    pub fn finish(self) -> (String, bool) {
        (self.kept.into_iter().collect(), self.truncated)
    }
}
