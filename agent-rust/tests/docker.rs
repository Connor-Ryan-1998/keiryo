use chrono::{DateTime, Utc};
use monitoring_agent::{docker::scan_logs, logquery::Condition};
use std::{
    io::{self, Read},
    time::{Duration, Instant},
};

const L1: &str = "2026-12-05T01:00:00.000000000Z {\"DownstreamStatus\":200}\n";
const L2: &str = "2026-12-05T02:00:00.000000000Z {\"DownstreamStatus\":502}\n";
const L3: &str = "2026-12-05T03:00:00.000000000Z plain text\n";

fn frame(payload: &str) -> Vec<u8> {
    let mut f = vec![1, 0, 0, 0];
    f.extend_from_slice(&(payload.len() as u32).to_be_bytes());
    f.extend_from_slice(payload.as_bytes());
    f
}
fn frames(lines: &[&str]) -> Vec<u8> {
    lines.iter().flat_map(|l| frame(l)).collect()
}
fn at(s: &str) -> DateTime<Utc> {
    s.parse().unwrap()
}
fn errors() -> Vec<Condition> {
    vec![
        serde_json::from_value(
            serde_json::json!({"field":"DownstreamStatus","op":"ge","value":500}),
        )
        .unwrap(),
    ]
}
fn later() -> Instant {
    Instant::now() + Duration::from_secs(5)
}

#[test]
fn scan_filters_and_keeps_timestamps() {
    let data = frames(&[L1, L2, L3]);
    let s = scan_logs(data.as_slice(), false, &errors(), 10, 1000, later()).unwrap();
    assert_eq!(s.text, L2);
    assert_eq!(s.oldest, Some(at("2026-12-05T01:00:00Z")));
    assert_eq!(s.scanned_until, Some(at("2026-12-05T03:00:00Z")));
    assert!(!s.truncated && !s.incomplete);
}

#[test]
fn scan_tty_stream_without_frames() {
    let data = format!("{L1}{L2}{L3}");
    let s = scan_logs(data.as_bytes(), true, &errors(), 10, 1000, later()).unwrap();
    assert_eq!(s.text, L2);
    assert_eq!(s.oldest, Some(at("2026-12-05T01:00:00Z")));
}

#[test]
fn scan_without_conditions_returns_every_line() {
    let data = frames(&[L1, L3]);
    let s = scan_logs(data.as_slice(), false, &[], 10, 1000, later()).unwrap();
    assert_eq!(s.text, format!("{L1}{L3}"));
}

#[test]
fn scan_keeps_newest_when_over_cap() {
    let lines: Vec<String> = (1..=5)
        .map(|i| format!("2026-12-05T0{i}:00:00Z {{\"DownstreamStatus\":500}}\n"))
        .collect();
    let refs: Vec<&str> = lines.iter().map(String::as_str).collect();
    let data = frames(&refs);
    let s = scan_logs(data.as_slice(), false, &errors(), 2, 1000, later()).unwrap();
    assert_eq!(s.text, format!("{}{}", lines[3], lines[4]));
    assert!(s.truncated);
}

#[test]
fn scan_handles_lines_split_across_frames() {
    let (a, b) = L2.split_at(20);
    let data = frames(&[L1, a, b]);
    let s = scan_logs(data.as_slice(), false, &errors(), 10, 1000, later()).unwrap();
    assert_eq!(s.text, L2);
}

struct FailAfter(Vec<u8>, bool);
impl Read for FailAfter {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        if self.1 {
            return Err(io::ErrorKind::TimedOut.into());
        }
        let n = self.0.as_slice().read(buf)?;
        self.0.drain(..n);
        if self.0.is_empty() {
            self.1 = true;
        }
        Ok(n)
    }
}

#[test]
fn scan_marks_incomplete_on_read_error() {
    let s = scan_logs(
        FailAfter(frame(L2), false),
        false,
        &errors(),
        10,
        1000,
        later(),
    )
    .unwrap();
    assert!(s.incomplete);
    assert_eq!(s.text, L2);
    assert_eq!(s.scanned_until, Some(at("2026-12-05T02:00:00Z")));
}

#[test]
fn scan_errors_when_nothing_read() {
    assert!(scan_logs(FailAfter(vec![], true), false, &[], 10, 1000, later()).is_err());
}

#[test]
fn scan_rejects_invalid_frame_header() {
    let mut data = frame(L1);
    data[0] = 7;
    assert!(scan_logs(data.as_slice(), false, &[], 10, 1000, later()).is_err());
    assert!(scan_logs([1, 0, 0].as_slice(), false, &[], 10, 1000, later()).is_err());
}

#[test]
fn invalid_utf8_logs_still_respect_the_byte_limit() {
    let s = scan_logs(
        [255, 255, 255, 255, b'\n'].as_slice(),
        true,
        &[],
        10,
        4,
        later(),
    )
    .unwrap();
    assert!(s.text.len() <= 4);
}
