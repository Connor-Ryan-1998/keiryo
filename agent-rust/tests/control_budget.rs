use chrono::{TimeDelta, Utc};
use monitoring_agent::control::scan_budget;
use std::time::Duration;

#[test]
fn scan_budget_leaves_headroom_before_hub_expiry() {
    let now = Utc::now();
    // 45 s left: 10% headroom (4.5 s) so the result reaches the hub in time.
    assert_eq!(
        scan_budget(now + TimeDelta::seconds(45), now, 45),
        Duration::from_millis(40500)
    );
    // Short windows still keep at least 2 s.
    assert_eq!(
        scan_budget(now + TimeDelta::seconds(10), now, 60),
        Duration::from_secs(8)
    );
    // The agent's own limit still caps the scan.
    assert_eq!(
        scan_budget(now + TimeDelta::seconds(45), now, 15),
        Duration::from_secs(15)
    );
    assert!(scan_budget(now + TimeDelta::seconds(1), now, 45).is_zero());
    assert!(scan_budget(now - TimeDelta::seconds(1), now, 45).is_zero());
}
