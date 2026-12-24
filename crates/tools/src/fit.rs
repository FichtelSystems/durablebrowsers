//! Arguments as agents send them, made to fit a tool's schema: what can only mean one thing is taken as
//! that, and what cannot be right is refused in words that say what is.

use page::{Error, Kind};
use serde_json::{Map, Value};

use crate::Result;

/// Names agents use for an argument that is called something else.
const ALSO: &[(&str, &str)] = &[
    ("element", "ref"),
    ("id", "ref"),
    ("selector", "ref"),
    ("target", "ref"),
    ("address", "url"),
    ("value", "text"),
    ("value", "values"),
    ("option", "values"),
    ("options", "values"),
    ("content", "text"),
    ("seconds", "time"),
    ("to", "direction"),
    ("amount", "pixels"),
    ("distance", "pixels"),
    ("startRef", "from"),
    ("endRef", "to"),
    ("keys", "key"),
    ("name", "secret"),
    ("script", "expression"),
    ("code", "expression"),
    ("function", "expression"),
    ("sessionId", "session"),
    ("session_id", "session"),
    ("browser", "session"),
    ("full_page", "fullPage"),
    ("max_chars", "maxChars"),
];

/// Words agents use for a choice that is called something else.
const MEANS: &[(&str, &str)] = &[
    ("new", "open"),
    ("create", "open"),
    ("switch", "select"),
    ("activate", "select"),
    ("remove", "close"),
    ("save", "export"),
    ("load", "import"),
    ("warning", "warn"),
];

/// Fits the arguments of a call. `hidden` are names the tool takes that its schema leaves out.
pub(crate) fn fit(tool: &str, schema: &Value, hidden: &[&str], args: Value) -> Result<Value> {
    let args = match args {
        Value::Null => Map::new(),
        Value::Object(args) => args,
        // The whole of them as one text.
        Value::String(text) if text.trim().is_empty() => Map::new(),
        Value::String(text) => match serde_json::from_str(&text) {
            Ok(Value::Object(args)) => args,
            _ => return Err(wrong(format!("{tool} takes its arguments as an object."))),
        },
        _ => return Err(wrong(format!("{tool} takes its arguments as an object."))),
    };
    object(tool, "", schema, hidden, args).map(Value::Object)
}

fn wrong(text: String) -> Error {
    Error::new(Kind::Argument, text)
}

fn object(
    tool: &str,
    at: &str,
    schema: &Value,
    hidden: &[&str],
    args: Map<String, Value>,
) -> Result<Map<String, Value>> {
    let Some(known) = schema["properties"].as_object() else {
        return Ok(args);
    };
    let free = schema.get("additionalProperties").is_some();
    let mut fitted = Map::new();
    for (name, value) in args {
        // A null says nothing.
        if value.is_null() {
            continue;
        }
        let Some(name) = named(&name, known, hidden, free) else {
            return Err(unknown(tool, at, &name, known));
        };
        let value = match (name.as_str(), &value) {
            ("ref" | "from" | "to", Value::String(text)) => bare_ref(text).into(),
            ("fields", Value::Object(fields)) => by_ref(fields).unwrap_or(value),
            _ => value,
        };
        let value = match known.get(&name) {
            Some(schema) => fitting(tool, &path(at, &name), schema, value)?,
            None => value,
        };
        fitted.insert(name, value);
    }
    let required = schema["required"].as_array().into_iter().flatten();
    for name in required.filter_map(Value::as_str) {
        if !fitted.contains_key(name) {
            let what = known[name]["description"].as_str().unwrap_or_default();
            let what = if what.is_empty() {
                String::new()
            } else {
                format!(": {}", what.trim_end_matches('.'))
            };
            return Err(wrong(format!("{tool} needs `{}`{what}.", path(at, name))));
        }
    }
    Ok(fitted)
}

/// `e4` of `[ref=e4]`, `ref=e4` or `@e4`.
fn bare_ref(text: &str) -> &str {
    let bare = text.trim().trim_matches(|c| "[]@".contains(c));
    let bare = bare.strip_prefix("ref=").unwrap_or(bare);
    if is_ref(bare) { bare } else { text }
}

/// `e4`, or `t2e4` in another tab.
pub(crate) fn is_ref(text: &str) -> bool {
    let numbers = text.strip_prefix('t').unwrap_or(text).split('e');
    let number = |n: &str| n.bytes().all(|b| b.is_ascii_digit());
    let numbers: Vec<_> = numbers.collect();
    numbers.len() == 2
        && numbers.iter().all(|n| number(n))
        && numbers[0].is_empty() != text.starts_with('t')
        && !numbers[1].is_empty()
}

/// `{"e1": "Ada"}` as the list of fields that it means.
fn by_ref(fields: &Map<String, Value>) -> Option<Value> {
    let known = !fields.is_empty() && fields.keys().all(|name| is_ref(bare_ref(name)));
    known.then(|| {
        let field = |(name, value): (&String, &Value)| {
            serde_json::json!({"ref": bare_ref(name), "value": value})
        };
        fields.iter().map(field).collect()
    })
}

fn path(at: &str, name: &str) -> String {
    if at.is_empty() {
        name.to_string()
    } else {
        format!("{at}.{name}")
    }
}

/// The name an argument has here, if it can only mean that one.
fn named(name: &str, known: &Map<String, Value>, hidden: &[&str], free: bool) -> Option<String> {
    if known.contains_key(name) || hidden.contains(&name) || free {
        return Some(name.to_string());
    }
    let plain = |n: &str| n.replace(['_', '-'], "").to_lowercase();
    if let Some(same) = known.keys().find(|k| plain(k) == plain(name)) {
        return Some(same.clone());
    }
    let also = ALSO
        .iter()
        .find(|(from, to)| *from == name && known.contains_key(*to));
    also.map(|(_, to)| to.to_string())
}

fn unknown(tool: &str, at: &str, name: &str, known: &Map<String, Value>) -> Error {
    let names: Vec<_> = known.keys().map(String::as_str).collect();
    let of = if at.is_empty() {
        String::new()
    } else {
        format!(" in `{at}`")
    };
    let near = names.iter().min_by_key(|k| distance(k, name));
    let near = near.filter(|k| distance(k, name) <= 2);
    let hint = near.map_or(String::new(), |k| format!(" Did you mean `{k}`?"));
    let name: String = name.chars().filter(|c| !c.is_control()).take(40).collect();
    wrong(format!(
        "{tool} has no argument `{name}`{of}.{hint} It takes: {}.",
        names.join(", ")
    ))
}

/// How many letters must change to make one word the other.
fn distance(a: &str, b: &str) -> usize {
    let b: Vec<char> = b.chars().take(40).collect();
    let mut row: Vec<usize> = (0..=b.len()).collect();
    for (i, x) in a.chars().enumerate() {
        let mut before = row[0];
        row[0] = i + 1;
        for (j, y) in b.iter().enumerate() {
            let changed = before + usize::from(x != *y);
            before = row[j + 1];
            row[j + 1] = changed.min(row[j] + 1).min(before + 1);
        }
    }
    row[b.len()]
}

fn fitting(tool: &str, at: &str, schema: &Value, value: Value) -> Result<Value> {
    let kinds: Vec<&str> = match &schema["type"] {
        Value::String(kind) => vec![kind.as_str()],
        Value::Array(kinds) => kinds.iter().filter_map(Value::as_str).collect(),
        _ => Vec::new(),
    };
    let value = if kinds.is_empty() || kinds.iter().any(|k| is(k, &value)) {
        value
    } else {
        let made = kinds.iter().find_map(|kind| read_as(kind, &value));
        made.ok_or_else(|| wrong(format!("{tool}: `{at}` is {}.", wanted(&kinds))))?
    };
    if let Some(choices) = schema["enum"].as_array()
        && !choices.contains(&value)
    {
        let same = |c: &&Value| match (c.as_str(), value.as_str()) {
            (Some(c), Some(v)) => c.eq_ignore_ascii_case(v.trim()),
            _ => false,
        };
        let means = |c: &&Value| {
            let said = value.as_str().map(str::to_ascii_lowercase);
            MEANS
                .iter()
                .any(|(word, choice)| said.as_deref() == Some(word) && **c == *choice)
        };
        let found = choices.iter().find(same);
        let found = found.or_else(|| choices.iter().find(means));
        return found.cloned().ok_or_else(|| {
            let choices: Vec<_> = choices.iter().filter_map(Value::as_str).collect();
            wrong(format!("{tool}: `{at}` is one of {}.", choices.join(", ")))
        });
    }
    match value {
        Value::Object(fields) => object(tool, at, schema, &[], fields).map(Value::Object),
        Value::Array(items) => {
            if let Some(most) = schema["maxItems"].as_u64()
                && items.len() as u64 > most
            {
                return Err(wrong(format!("{tool}: `{at}` has at most {most} entries.")));
            }
            let items = items.into_iter().enumerate();
            let fit = |(n, item)| match schema.get("items") {
                Some(schema) => fitting(tool, &format!("{at}[{n}]"), schema, item),
                None => Ok(item),
            };
            Ok(Value::Array(items.map(fit).collect::<Result<_>>()?))
        }
        mut value => {
            if let Some(mut number) = value.as_f64() {
                let least = schema["minimum"].as_f64().unwrap_or(f64::MIN);
                let most = schema["maximum"].as_f64().unwrap_or(f64::MAX);
                let told = schema["description"].as_str().unwrap_or_default();
                // So many seconds can only be milliseconds.
                if told.starts_with("Seconds")
                    && number >= 1000.0
                    && !(number <= most && most < f64::MAX)
                {
                    number /= 1000.0;
                    value = number.into();
                }
                if number < least || number > most {
                    return Err(wrong(format!("{tool}: `{at}` is {least} to {most}.")));
                }
            }
            Ok(value)
        }
    }
}

fn is(kind: &str, value: &Value) -> bool {
    match kind {
        "string" => value.is_string(),
        "integer" => value.is_i64() || value.is_u64(),
        "number" => value.is_number(),
        "boolean" => value.is_boolean(),
        "array" => value.is_array(),
        "object" => value.is_object(),
        _ => true,
    }
}

/// A value of another type that can only mean one of this.
fn read_as(kind: &str, value: &Value) -> Option<Value> {
    let text = value.as_str().map(str::trim);
    match kind {
        "string" => (value.is_number() || value.is_boolean()).then(|| value.to_string().into()),
        "integer" => {
            let number = text.map_or_else(|| value.as_f64(), |t| t.parse().ok())?;
            (number.fract() == 0.0 && number.abs() < 1e15).then(|| (number as i64).into())
        }
        "number" => {
            let number: f64 = text?.parse().ok()?;
            serde_json::Number::from_f64(number).map(Value::Number)
        }
        "boolean" => match text? {
            "true" | "yes" | "1" => Some(true.into()),
            "false" | "no" | "0" => Some(false.into()),
            _ => None,
        },
        "array" => {
            let read = text.and_then(|t| serde_json::from_str::<Value>(t).ok());
            match read {
                Some(list @ Value::Array(_)) => Some(list),
                // One entry without its brackets.
                _ => Some(Value::Array(vec![value.clone()])),
            }
        }
        "object" => serde_json::from_str::<Value>(text?)
            .ok()
            .filter(Value::is_object),
        _ => None,
    }
}

fn wanted(kinds: &[&str]) -> String {
    let words = kinds.iter().map(|kind| match *kind {
        "string" => "a text",
        "integer" => "a whole number",
        "number" => "a number",
        "boolean" => "true or false",
        "array" => "a list",
        "object" => "an object",
        kind => kind,
    });
    words.collect::<Vec<_>>().join(" or ")
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn schema() -> Value {
        json!({"type": "object", "required": ["ref"], "properties": {
            "ref": {"type": "string", "description": "From a snapshot, like e12."},
            "x": {"type": "number"},
            "times": {"type": "integer", "minimum": 1, "maximum": 5},
            "double": {"type": "boolean"},
            "button": {"enum": ["left", "right"]},
            "fullPage": {"type": "boolean"},
            "fields": {"type": "array", "maxItems": 2, "items": {"type": "object", "required": ["value"],
                "properties": {"ref": {"type": "string"}, "value": {"type": "string"}}}}
        }})
    }

    fn fitted(args: Value) -> Value {
        fit("browser_x", &schema(), &["clip"], args).unwrap()
    }

    fn refused(args: Value) -> String {
        let error = fit("browser_x", &schema(), &[], args).unwrap_err();
        assert_eq!(error.kind, Kind::Argument);
        error.text
    }

    #[test]
    fn what_can_only_mean_one_thing_is_taken() {
        assert_eq!(
            fitted(
                json!({"ref": "e1", "x": "12.5", "double": "true", "times": "3", "button": "Right", "full_page": true, "clip": {"x": 1}, "session": null})
            ),
            json!({"ref": "e1", "x": 12.5, "double": true, "times": 3, "button": "right", "fullPage": true, "clip": {"x": 1}})
        );
        assert_eq!(
            fitted(json!({"element": "e4", "times": 2.0})),
            json!({"ref": "e4", "times": 2})
        );
        assert_eq!(fitted(json!("{\"ref\": 7}")), json!({"ref": "7"}));
        assert_eq!(fitted(json!({"ref": "[ref=e4]"})), json!({"ref": "e4"}));
        assert!(
            is_ref("t2e14") && !is_ref("te1") && !is_ref("2e1") && !is_ref("e") && !is_ref("the")
        );
        assert_eq!(
            fitted(json!({"ref": "#send", "fields": {"e1": 5, "e2": "b"}})),
            json!({"ref": "#send", "fields": [{"ref": "e1", "value": "5"}, {"ref": "e2", "value": "b"}]})
        );
        let action = json!({"enum": ["list", "open", "select"]});
        assert_eq!(fitting("t", "a", &action, json!("New")).unwrap(), "open");
        // A list as text, and one entry without its brackets.
        let one = json!({"ref": "e1", "fields": [{"ref": "e2", "value": "5"}]});
        assert_eq!(
            fitted(json!({"ref": "e1", "fields": "[{\"ref\": \"e2\", \"value\": 5}]"})),
            one
        );
        assert_eq!(
            fitted(json!({"ref": "e1", "fields": {"ref": "e2", "value": 5}})),
            one
        );
    }

    #[test]
    fn milliseconds_in_place_of_seconds_are_read_as_such() {
        let seconds = json!({"type": "number", "description": "Seconds. Default 10."});
        let long = json!({"type": "number", "maximum": 1800, "description": "Seconds."});
        for (schema, given, read) in [
            (&seconds, json!(1500), json!(1.5)),
            (&seconds, json!(20), json!(20)),
            (&long, json!(1200), json!(1200)),
            (&long, json!(60_000), json!(60.0)),
        ] {
            assert_eq!(fitting("t", "a", schema, given).unwrap(), read);
        }
    }

    #[test]
    fn what_cannot_be_right_is_said_with_what_is() {
        assert_eq!(
            refused(json!({})),
            "browser_x needs `ref`: From a snapshot, like e12."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "dubble": true})),
            "browser_x has no argument `dubble`. Did you mean `double`? It takes: ref, x, times, double, button, fullPage, fields."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "button": "center"})),
            "browser_x: `button` is one of left, right."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "x": "wide"})),
            "browser_x: `x` is a number."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "times": 9})),
            "browser_x: `times` is 1 to 5."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "fields": [{"ref": "e2"}]})),
            "browser_x needs `fields[0].value`."
        );
        assert_eq!(
            refused(json!({"ref": "e1", "fields": [{"value": "a", "name": "b"}]})),
            "browser_x has no argument `name` in `fields[0]`. It takes: ref, value."
        );
        assert!(refused(json!([1])).contains("as an object"));
    }
}
