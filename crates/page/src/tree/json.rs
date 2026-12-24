//! What `Accessibility.getFullAXTree` answers, as far as it is read, borrowed from the message.

use std::borrow::Cow;
use std::fmt;

use serde::de::{Deserialize, Deserializer, IgnoredAny, MapAccess, SeqAccess, Visitor};

#[derive(serde::Deserialize)]
pub(super) struct Tree<'a> {
    #[serde(borrow)]
    pub(super) nodes: Vec<Node<'a>>,
}

#[derive(serde::Deserialize)]
pub(super) struct Node<'a> {
    #[serde(borrow, default, rename = "nodeId")]
    pub(super) id: Text<'a>,
    #[serde(default)]
    pub(super) ignored: bool,
    #[serde(borrow, default)]
    pub(super) role: Option<Held<'a>>,
    #[serde(borrow, default)]
    pub(super) name: Option<Held<'a>>,
    #[serde(borrow, default)]
    pub(super) value: Option<Held<'a>>,
    #[serde(borrow, default, rename = "properties")]
    pub(super) props: Vec<Prop<'a>>,
    #[serde(borrow, default, rename = "parentId")]
    pub(super) parent: Text<'a>,
    #[serde(borrow, default, rename = "childIds")]
    pub(super) kids: Vec<Text<'a>>,
    #[serde(default, rename = "backendDOMNodeId")]
    pub(super) backend: i64,
}

#[derive(serde::Deserialize)]
pub(super) struct Held<'a> {
    #[serde(borrow, default)]
    pub(super) value: Text<'a>,
}

#[derive(serde::Deserialize)]
pub(super) struct Prop<'a> {
    #[serde(borrow)]
    pub(super) name: Text<'a>,
    #[serde(borrow)]
    pub(super) value: Held<'a>,
}

/// The little of a tree that finds the frames in it.
#[derive(serde::Deserialize)]
pub(super) struct Bones<'a> {
    #[serde(borrow)]
    pub(super) nodes: Vec<Bone<'a>>,
}

#[derive(serde::Deserialize)]
pub(super) struct Bone<'a> {
    #[serde(borrow, default, rename = "nodeId")]
    pub(super) id: Text<'a>,
    #[serde(default)]
    pub(super) ignored: bool,
    #[serde(borrow, default)]
    pub(super) role: Option<Held<'a>>,
    #[serde(borrow, default, rename = "childIds")]
    pub(super) kids: Vec<Text<'a>>,
    #[serde(default, rename = "backendDOMNodeId")]
    pub(super) backend: i64,
}

/// A string, or a number or a truth value as it is written; anything else is no text.
#[derive(Default)]
pub(super) struct Text<'a>(pub(super) Cow<'a, str>);

impl<'de: 'a, 'a> Deserialize<'de> for Text<'a> {
    fn deserialize<D: Deserializer<'de>>(from: D) -> Result<Self, D::Error> {
        from.deserialize_any(Read)
    }
}

struct Read;

impl<'de> Visitor<'de> for Read {
    type Value = Text<'de>;

    fn expecting(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("a value")
    }

    fn visit_borrowed_str<E>(self, v: &'de str) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Borrowed(v)))
    }

    fn visit_str<E>(self, v: &str) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Owned(v.to_string())))
    }

    fn visit_bool<E>(self, v: bool) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Borrowed(if v { "true" } else { "false" })))
    }

    fn visit_i64<E>(self, v: i64) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Owned(v.to_string())))
    }

    fn visit_u64<E>(self, v: u64) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Owned(v.to_string())))
    }

    fn visit_f64<E>(self, v: f64) -> Result<Text<'de>, E> {
        Ok(Text(Cow::Owned(v.to_string())))
    }

    fn visit_unit<E>(self) -> Result<Text<'de>, E> {
        Ok(Text::default())
    }

    fn visit_seq<A: SeqAccess<'de>>(self, mut seq: A) -> Result<Text<'de>, A::Error> {
        while seq.next_element::<IgnoredAny>()?.is_some() {}
        Ok(Text::default())
    }

    fn visit_map<A: MapAccess<'de>>(self, mut map: A) -> Result<Text<'de>, A::Error> {
        while map.next_entry::<IgnoredAny, IgnoredAny>()?.is_some() {}
        Ok(Text::default())
    }
}
