//! Which children of a line are the same ones as before.

use std::collections::HashMap;

/// Bounds the table that compares two lists: longer ones are compared by what is in each only once.
const TABLE: usize = 1 << 20;

/// What an item is compared by, the surest first: it and all it holds is equal; it has the same ref, or the
/// same role and name; it is the same kind of item.
pub(super) type Keys = [u64; 3];

/// For each new item the old one it is, in order.
pub(super) fn pairs(old: &[Keys], new: &[Keys]) -> Vec<Option<usize>> {
    let mut pair = vec![None; new.len()];
    for key in 0..2 {
        gaps(old.len(), &mut pair, |pair, (o, n), (oe, ne)| {
            common(&old[..oe], &new[..ne], key, (o, n), pair);
        });
    }
    // What stands in the place of another of its kind is that one, changed.
    gaps(old.len(), &mut pair, |pair, (mut o, n), (oe, ne)| {
        if (oe - o).saturating_mul(ne - n) > 4 * TABLE {
            return;
        }
        for at in n..ne {
            if let Some(same) = (o..oe).find(|o| old[*o][2] == new[at][2]) {
                pair[at] = Some(same);
                o = same + 1;
            }
        }
    });
    pair
}

/// Calls `fill` for every stretch between two paired items that has unpaired ones on both sides.
fn gaps(
    old: usize,
    pair: &mut [Option<usize>],
    mut fill: impl FnMut(&mut [Option<usize>], (usize, usize), (usize, usize)),
) {
    let (mut o, mut n) = (0, 0);
    for at in 0..=pair.len() {
        let end = if at == pair.len() {
            Some(old)
        } else {
            pair[at]
        };
        let Some(end) = end else { continue };
        if o < end && n < at {
            fill(pair, (o, n), (end, at));
        }
        (o, n) = (end + 1, at + 1);
    }
}

/// Pairs the longest run of equal keys that two lists have in common, from `(o, n)` to their ends.
fn common(
    old: &[Keys],
    new: &[Keys],
    key: usize,
    (mut o, mut n): (usize, usize),
    pair: &mut [Option<usize>],
) {
    let (mut oe, mut ne) = (old.len(), new.len());
    while o < oe && n < ne && old[o][key] == new[n][key] {
        pair[n] = Some(o);
        (o, n) = (o + 1, n + 1);
    }
    while o < oe && n < ne && old[oe - 1][key] == new[ne - 1][key] {
        (oe, ne) = (oe - 1, ne - 1);
        pair[ne] = Some(oe);
    }
    if o == oe || n == ne {
        return;
    }
    if (oe - o) * (ne - n) <= TABLE {
        table(&old[..oe], &new[..ne], key, (o, n), pair);
        return;
    }
    // Too long to compare each with each: what is in both lists once holds the rest in place.
    let mut from = (o, n);
    let anchors = anchors(&old[..oe], &new[..ne], key, (o, n));
    if anchors.is_empty() {
        return;
    }
    for (o, n) in anchors.into_iter().chain([(oe, ne)]) {
        if from.0 < o && from.1 < n {
            common(&old[..o], &new[..n], key, from, pair);
        }
        if o < oe {
            pair[n] = Some(o);
        }
        from = (o + 1, n + 1);
    }
}

fn table(
    old: &[Keys],
    new: &[Keys],
    key: usize,
    (o, n): (usize, usize),
    pair: &mut [Option<usize>],
) {
    let (old, new_) = (&old[o..], &new[n..]);
    let width = new_.len() + 1;
    let mut longest = vec![0u32; (old.len() + 1) * width];
    for i in (0..old.len()).rev() {
        for j in (0..new_.len()).rev() {
            longest[i * width + j] = if old[i][key] == new_[j][key] {
                longest[(i + 1) * width + j + 1] + 1
            } else {
                longest[(i + 1) * width + j].max(longest[i * width + j + 1])
            };
        }
    }
    let (mut i, mut j) = (0, 0);
    while i < old.len() && j < new_.len() {
        if old[i][key] == new_[j][key] {
            pair[n + j] = Some(o + i);
            (i, j) = (i + 1, j + 1);
        } else if longest[(i + 1) * width + j] >= longest[i * width + j + 1] {
            i += 1;
        } else {
            j += 1;
        }
    }
}

/// The longest run of keys that are in both lists exactly once.
fn anchors(old: &[Keys], new: &[Keys], key: usize, (o, n): (usize, usize)) -> Vec<(usize, usize)> {
    #[derive(Default)]
    struct Seen {
        old: (usize, usize),
        new: usize,
    }
    let mut seen: HashMap<u64, Seen> = HashMap::new();
    for (at, keys) in old.iter().enumerate().skip(o) {
        let seen = seen.entry(keys[key]).or_default();
        seen.old = (seen.old.0 + 1, at);
    }
    for keys in &new[n..] {
        if let Some(seen) = seen.get_mut(&keys[key]) {
            seen.new += 1;
        }
    }
    let once = new.iter().enumerate().skip(n).filter_map(|(at, keys)| {
        let seen = seen.get(&keys[key])?;
        (seen.new == 1 && seen.old.0 == 1).then_some((seen.old.1, at))
    });
    // The longest rising run: the ends of the best runs of each length, and what came before each.
    let once: Vec<(usize, usize)> = once.collect();
    let mut ends: Vec<usize> = Vec::new();
    let mut before = vec![usize::MAX; once.len()];
    for (i, (o, _)) in once.iter().enumerate() {
        let place = ends.partition_point(|end| once[*end].0 < *o);
        if place > 0 {
            before[i] = ends[place - 1];
        }
        match ends.get_mut(place) {
            Some(end) => *end = i,
            None => ends.push(i),
        }
    }
    let mut run = Vec::with_capacity(ends.len());
    let mut at = ends.last().copied().unwrap_or(usize::MAX);
    while let Some(pair) = once.get(at) {
        run.push(*pair);
        at = before[at];
    }
    run.reverse();
    run
}
