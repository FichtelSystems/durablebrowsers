//! What a script looks like, before it runs.

pub(super) const NO_CODE_AFTER: [char; 5] = [';', ' ', '\n', '\t', '\r'];

/// Whether a function is all that a script is, with nothing around it but brackets and comments: one that a
/// script merely answers with is not called.
pub(super) fn is_whole(script: &str, function: &str) -> bool {
    let Some(at) = script.find(function) else {
        return false;
    };
    let mut before = &script[..at];
    loop {
        let rest = without_comments(before).trim_start_matches('(');
        if rest.len() == before.len() {
            break;
        }
        before = rest;
    }
    let after =
        script[at + function.len()..].trim_end_matches(|c| NO_CODE_AFTER.contains(&c) || c == ')');
    before.is_empty() && after.is_empty()
}

/// A script from its first word on.
pub(super) fn without_comments(script: &str) -> &str {
    let mut rest = script.trim_start();
    loop {
        let end = if rest.starts_with("//") {
            rest.find('\n').map(|i| i + 1)
        } else if rest.starts_with("/*") {
            rest.find("*/").map(|i| i + 2)
        } else {
            None
        };
        let Some(end) = end else { return rest };
        rest = rest[end..].trim_start();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_function_that_is_the_whole_script_is_called() {
        for script in [
            "() => 1",
            "(() => 1)",
            "() => 1;",
            "// what it does\n/* and how */ () => 1",
        ] {
            assert!(is_whole(script, "() => 1"), "{script}");
        }
        for script in ["window.f = () => 1", "f", "const f = () => 1; f"] {
            assert!(!is_whole(script, "() => 1"), "{script}");
        }
    }
}
