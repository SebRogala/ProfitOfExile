//! The explicit rule layer that sits **on top of** the EV ranking (POE-170).
//!
//! Nothing in this file exists in the Python prototype, and that is the point:
//! measured on the real boards, the rollout splits the options R1/R2/RS decide
//! by 0.001–0.007 — noise, no opinion (TEMPLE-CORE-RULES §6c). The rules do not
//! *emerge* from the rollout and must be encoded, the same treatment RV already
//! had.
//!
//! # Which decision each layer owns
//!
//! **MEASURED over the 11-board live build.** Every EV *miss* on the
//! scoreboard is a door call, and all but one of its successes is an architect
//! call — board 5 (Passageways) was a door call the EV got right. Boards 5, 7,
//! 8, 11 and Case 5 separate the two kills by 3–7 points, while boards 1 (R1),
//! 3 (RS) and 4 (R2) split the doors by 0.001–0.007 and were all wrong. So the
//! two axes get opposite treatment:
//!
//! - the **kill** is ranked by EV, with the architect rules breaking ties
//!   inside the rollout's own noise band ([`noise_margin`]);
//! - the **door set** is ranked by the chain, with EV breaking *its* ties.
//!
//! That is not a hedge. Sebastian declines to connect to the Entrance while the
//! budget is long (*"we are still 10 incursions left, so no need to connect to
//! entrance at all — if the room would be gem/corruption, that's entrance
//! pick"*), and the score only counts what the Entrance reaches, so the rollout
//! will always want the merge. The spec's own answer is that connectivity is
//! **instrumental, not terminal**, and the chain is where that lives.
//!
//! # The chain
//!
//! `no-Cradle Apex connection > RV > RU > R1-apex-reaches > R1-apex-adjacent >
//! RD > R2 > RA > R1-gradient > RS`, and generic cluster-merging ranked below R2 while no cluster holds
//! value.
//!
//! That order is not a description of [`DoorKey`] — it IS [`DoorKey`], read off
//! its field order by the derived lexicographic `Ord`. Reordering the fields
//! reorders the chain.
//!
//! RU and RD sit *inside* the chain at those two positions rather than beside
//! it, and each is bounded by what it sits under: RU vetoes everything below it
//! but never RV, so an option that dilutes a saturated upgrade room still wins
//! when it is the one that connects value; RD is a count of corridors opened
//! and outranks R2, but not R1-apex, so spending both keys beats a tidier merge
//! and still loses to banking the Apex.
//!
//! Two placements deserve their justification in the file rather than a commit
//! message:
//!
//! - **R1-gradient sits below R2, not beside R1-apex.** Live board 1's second
//!   key (Tombs row C over Cellar row D) had R2 tied, so it cannot order the
//!   two; live board 4 took a lone singleton over a 5+5 merge, which R2
//!   explains and a gradient above R2 could contradict. Below R2 is the only
//!   placement consistent with every measured board.
//! - **RA — *"faster arrival"* — sits between R2 and R1-gradient.** Measured
//!   on the Corruption Chamber board (2026-09-09,
//!   [`super::cases::case_9_corruption_chamber_arrival`]): standing in C1 with
//!   the Apex already in your own cluster, both C0 and D1 lie in the Entrance
//!   cluster, so RV and R2 tie and the row gradient took Banquet Hall (row C)
//!   over Strongbox Chamber (row D) — the corridor that leaves the Entrance
//!   seven hops from the Apex instead of five. Sebastian's call: *"both are
//!   open, and the middle is faster to arrive"* — when two doors connect the
//!   same thing, the one that arrives faster wins. Below R2 because his
//!   condition was a TIE on the doors: RA must never change which value a
//!   door connects or how much it merges. Above the gradient because the
//!   gradient is the rule it corrects — the far end's row is a proxy for
//!   "closer to the Apex", and once the walk itself is measurable the proxy
//!   yields to it. The walk is [`super::state::Walks`], the same three walks
//!   in the same order the convenience door ranks by, so the faint mark and
//!   the bright one agree on what "shorter" means.
//! - **Generic cluster-merging is not a separate rule.** It is R2 scoring
//!   badly: [`DoorScore::r2`] sums the sizes of the components each door joins
//!   and prefers the smaller total, so "attach a singleton" (5+1) outranks
//!   "merge two fives" (5+5) without a second mechanism.
//! - **R1-apex is two levels, not one.** Measured on the Lightning Workshop
//!   board (2026-09-03, [`super::cases::case_8_lightning_workshop`]): standing
//!   in C1 with one key, both candidate corridors land on a B slot, so a single
//!   Apex/Apex-adjacent flag scored them equal and the next key down decided.
//!   That handed the board to B1 — R2 prefers the smaller merge and B1 is a
//!   lone singleton, while B0 already sits in a two-slot component with the
//!   Apex because A0-B0 is open. Sebastian's call is that connecting to a slot
//!   ALREADY wired to the Apex *reaches* the Apex and must outrank a slot that
//!   is merely Apex-adjacent, so the flag is split into
//!   [`DoorKey::r1_apex_reaches`] ranked above [`DoorKey::r1_apex_adjacent`].
//!
//! Hub degree is **not** a rule (re-checked 2026-08-18: board 1 was decided by
//! the row gradient, and the hub reading of it was commentary).

use std::collections::BTreeSet;

use crate::temple::lattice::{Edge, Slot};
use crate::temple::rooms::OfferKind;
use crate::temple::strategy::{Line, StrategyProfile, Tier};

use super::rollout::Valuation;
use super::state::{
    bits, component, lattice_degree, mask_holds, mask_of, neighbour_masks, BoardState, SlotMask,
    Walks,
};

/// EV gap below which two options are treated as indistinguishable and the
/// priority chain decides instead.
///
/// A floor, not the whole margin — [`noise_margin`] widens it to the rollout's
/// own standard error. The floor exists so the chain still decides a genuine
/// coin flip at large rollout counts: live board 1 split by 0.007 and case 6 by
/// 0.001, both far under any sampling error.
///
/// **Stated against [`crate::temple::strategy::REFERENCE_TOP_ROOM_VALUE`]**,
/// which is the scale `cradle_apex` scores on. It is an EV gap in SCORE
/// units, so a chaos-denominated profile (POE-257) reads it through
/// [`StrategyProfile::value_scale`] — 0.05 out of 9 stays 0.05 out of 9,
/// whatever 9 has become.
pub const NOISE_FLOOR: f64 = 0.05;

/// How many standard errors wide the indistinguishable band is.
///
/// It gates the **architect** axis only. At 400 rollouts the standard error of
/// one option's mean is ≈0.15, so this is a band of ≈0.45; every board where
/// the two kills genuinely differ separates them by 3–7 points, an order of
/// magnitude clear of it, and every board where the kill is a free choice
/// (R0 — both architects worthless) has the two within noise by construction.
/// 3 is the conventional "cannot distinguish these" threshold and sits in the
/// middle of that gap.
const NOISE_SIGMAS: f64 = 3.0;

/// The margin two EVs must differ by before the ranking trusts the difference.
///
/// [`NOISE_SIGMAS`] standard errors of the best estimate, floored at
/// [`NOISE_FLOOR`] **in the profile's own units**. The floor carries boards
/// where the rollout count is high enough that the standard error vanishes but
/// the options are still a genuine coin flip — live board 1 split by 0.007 and
/// case 6 by 0.001.
///
/// The sigma term needs no scaling: a standard error is measured in the same
/// units as the scores it came from, so it moves with them on its own. Only
/// the floor is a stated magnitude, and it is the only thing `profile` is read
/// for.
pub fn noise_margin(profile: &StrategyProfile, best_stderr: f64) -> f64 {
    (NOISE_FLOOR * profile.value_scale()).max(NOISE_SIGMAS * best_stderr)
}

// ------------------------------------------------------------- decisions ----

/// One architect kill, already resolved through
/// [`crate::temple::rooms::resolve_offer`].
#[derive(Debug, Clone, PartialEq)]
pub struct ArchitectChoice {
    /// Index into the panel's architect list, so the overlay can point at the
    /// right block.
    pub offer_index: usize,
    /// The architect's own name, as the panel printed it.
    pub architect_name: String,
    /// Resident (`change`) or non-resident (`upgrade`).
    pub kind: OfferKind,
    /// The line the kill actually builds.
    pub line: Line,
    /// The tier resolved by [`crate::temple::facts::landing_tier`].
    pub built_tier: Tier,
    /// The room name to show — the resolved one, never the panel's wording.
    pub display_name: &'static str,
}

/// One legal move: a kill, and the set of corridors to spend the keys on.
#[derive(Debug, Clone, PartialEq)]
pub struct Decision {
    /// `None` only when no architect block could be resolved at all; the door
    /// half of the advice is still worth ranking.
    pub architect: Option<ArchitectChoice>,
    /// The corridors to open. Empty is legal and sometimes optimal (RU).
    pub doors: BTreeSet<Edge>,
}

/// Why an option is where it is.
#[derive(Debug, Clone, PartialEq)]
pub enum Reason {
    /// RV — the door set shortens the hop distance from a valuable room to the
    /// Entrance component. `None` hops means "no path at all yet".
    Rv {
        line: Line,
        before: Option<usize>,
        after: Option<usize>,
    },
    /// RV, on the excluded side: this option leaves the valuable room stranded.
    RvGamble { line: Line, hops: Option<usize> },
    /// RV generalised — the door set brings a cluster that already holds a
    /// target-line room into the Entrance component.
    RvMerge { rooms: usize },
    /// R1-apex — a door whose far end is the Apex, or one of the only two
    /// slots that can ever open an Apex corridor.
    ///
    /// `reaches_apex` is the level the option achieved: `true` when the far end
    /// is the Apex itself or a B slot already wired to it, `false` when the far
    /// end is Apex-adjacent but no A0 corridor is open there yet.
    R1Apex { reaches_apex: bool },
    /// R2 — merges the smallest components available.
    R2 { joined: usize },
    /// RA — the walk the set leaves behind: Entrance → Apex, and Entrance →
    /// the wanted rooms summed. `None` Apex means no open path reaches it.
    FasterArrival {
        apex: Option<usize>,
        targets: usize,
        rooms: usize,
    },
    /// R1 gradient — connects toward the top of the board.
    R1Gradient { row: u8 },
    /// RS — connects the scarcer slot, the one with fewer lattice neighbours.
    Rs { degree: usize },
    /// RU — the option would dilute a saturated upgrade room's target pool.
    Ru { slot: Slot, targets: usize, connected: usize },
    /// RD — opening a door beats opening none, absent a reason not to.
    Rd,
    /// RC — next to a built upgrade room, spend the architect on the line and
    /// let the shrine supply the tier.
    Rc { upgrader: Slot },
    /// RT — take the upgrade line speculatively while no valuable room exists.
    Rt,
    /// R4 — max a junk room to tier 3 so it leaves the drop pool.
    R4,
    /// R4's carve-out — keep this slot in the pool, an adjacent Shrine/Sanctum
    /// can still hit it.
    R4PoolCarveOut { upgrader: Slot },
    /// R4's carve-out, on the excluded side: this kill could take the slot to
    /// tier 3 and destroy the only thing an adjacent Shrine/Sanctum can still
    /// lift. Never a Temple Nexus: it lifts every neighbour.
    R4CarveOutVeto { upgrader: Slot },
    /// `reroll_until_favourable` — no favourable line exists, so change rather
    /// than upgrade junk.
    RerollUntilFavourable,
    /// The kill advances one of the strategy's target lines.
    AdvancesTarget { line: Line },
    /// No key dropped, so there is no door decision to make.
    ZeroKey,
    /// A key dropped but every corridor from here is pointless — its far end
    /// already shares this room's component — so there is nothing to buy.
    NoUsableDoor,
    /// RU declined the key: every corridor worth a key would dilute an upgrade
    /// room whose picks are currently certainties. Case 5's actual reason.
    RuDeclined { slot: Slot },
    /// Equal architect rules inside the noise band were ordered by the sheet's pick order.
    GradeFallback,
    /// The rollout separated the architects beyond the noise band.
    ExpectedValue,
    /// A kill that builds on the Cradle of Creation line ranks first
    /// whatever the rest of the chain prefers.
    ArchitectPriority,
}

impl Reason {
    /// One short line for the overlay. A bare score cannot be audited.
    pub fn describe(&self) -> String {
        match self {
            Reason::Rv { line, before, after } => format!(
                "RV: connects the {} room toward the Entrance ({} → {} hops)",
                line.key(),
                describe_hops(*before),
                describe_hops(*after)
            ),
            Reason::RvGamble { line, hops } => format!(
                "RV gamble: leaves the {} room {} from the Entrance",
                line.key(),
                match hops {
                    Some(hops) => format!("{hops} hops"),
                    None => "unreachable".to_string(),
                }
            ),
            Reason::RvMerge { rooms } => format!(
                "RV: connects {rooms} target-line room(s) to the Entrance"
            ),
            Reason::R1Apex { reaches_apex: true } => {
                "R1: reaches the Apex — the far slot is already connected to it".to_string()
            }
            Reason::R1Apex { reaches_apex: false } => "R1: reaches an Apex-adjacent slot — \
                 only B0/B1 can ever open the Apex"
                .to_string(),
            Reason::R2 { joined } => format!("R2: merges the smallest clusters ({joined} rooms)"),
            Reason::FasterArrival {
                apex,
                targets,
                rooms,
            } => {
                let mut line =
                    format!("RA: faster arrival — Entrance → Apex {} hops", describe_hops(*apex));
                if *rooms > 0 {
                    line.push_str(&format!(
                        ", → {rooms} wanted room{} {targets} hops",
                        if *rooms == 1 { "" } else { "s" }
                    ));
                }
                line
            }
            Reason::R1Gradient { row } => {
                format!("R1: connects upward, to row {}", (b'A' + row) as char)
            }
            Reason::Rs { degree } => {
                format!("RS: connects the scarcer slot ({degree} lattice neighbours)")
            }
            Reason::Ru {
                slot,
                targets,
                connected,
            } => format!(
                "RU: would dilute {} — {targets} picks over {connected} connected neighbours",
                slot.as_str()
            ),
            Reason::Rd => "RD: an open room pays, and the chance may not come again".to_string(),
            Reason::Rc { upgrader } => format!(
                "RC: {} supplies the tier, so spend the architect on the line",
                upgrader.as_str()
            ),
            Reason::Rt => "RT: no valuable room on the board yet, so take the upgrade line"
                .to_string(),
            Reason::R4 => "R4: maxes a junk room out of the drop pool".to_string(),
            Reason::R4PoolCarveOut { upgrader } => format!(
                "R4 carve-out: stays in the pool as a live target of {}",
                upgrader.as_str()
            ),
            Reason::R4CarveOutVeto { upgrader } => format!(
                "R4 carve-out: maxing this room would cost {} its only live target",
                upgrader.as_str()
            ),
            Reason::RerollUntilFavourable => {
                "no favourable line on the board, so change rather than upgrade junk".to_string()
            }
            Reason::AdvancesTarget { line } => {
                format!("advances the {} line", line.key())
            }
            Reason::ZeroKey => "no key dropped — there is no passage to buy".to_string(),
            Reason::NoUsableDoor => {
                "no corridor left worth a key — every closed one leads back into this room's \
                 own cluster"
                    .to_string()
            }
            Reason::RuDeclined { slot } => format!(
                "RU: every corridor a key could buy would dilute {}, so open nothing",
                slot.as_str()
            ),
            Reason::GradeFallback => {
                "unpriced fallback: rollouts within noise, so the sheet's room order breaks equal architect rules".to_string()
            }
            Reason::ExpectedValue => "architect ranked on expected value; architect tie-breaks did not decide it".to_string(),
            Reason::ArchitectPriority => {
                "priority: Cradle of Creation — kill this architect so Xipocado builds it"
                    .to_string()
            }
        }
    }
}

// ----------------------------------------------------------- enumeration ----

/// Every legal door set for the current room.
///
/// - **Pointless doors are excluded.** A corridor whose endpoints already share
///   a component cannot change reachability, so it is exactly equal to opening
///   nothing and strictly dominated by any other door. It was polluting the
///   prototype's rankings until 2026-08-07.
/// - **Redundant pairs are excluded** for the same reason one step later: two
///   keys spent on two doors into the *same* component buy one merge.
/// - The **empty set is always legal** — RU makes it optimal on Case 5, and a
///   zero-key incursion makes it the only option.
///
/// - **Degree-priced corridors survive the exclusion** — "cannot change
///   reachability" is not the same as "cannot change anything". RU prices a
///   tier-1/2 upgrade room's connected degree, so a corridor is kept, same
///   component or not, whenever either endpoint is — or the kill makes it — such
///   a room. Measured on Case 5, where the old filter reached "open nothing" by
///   never enumerating the doors RU actually declined (printing
///   [`Reason::NoUsableDoor`] where the reason was RU), and could not enumerate
///   the real move at all on a tier-2 room one connection short of saturation.
///   This narrowing is what makes enumeration architect-dependent. Whether the
///   raise is worth a key stays RU's call: a saturated room's corridors are
///   enumerated here and declined there.
pub fn door_sets(
    board: &BoardState,
    position: Slot,
    keys: u8,
    architect: Option<&ArchitectChoice>,
) -> Vec<BTreeSet<Edge>> {
    let mut sets = vec![BTreeSet::new()];
    if keys == 0 {
        return sets;
    }
    let open = board.adjacency();
    let mine = component(&open, position);
    let position_priced = match architect {
        Some(choice) => degree_priced(Some(&choice.line), choice.built_tier),
        None => degree_priced(board.line(position), board.tier(position)),
    };
    // Every corridor from the position raises the position's own degree, so a
    // priced position prices them all; otherwise only the far end can.
    let priced = |far: Slot| position_priced || degree_priced(board.line(far), board.tier(far));
    let candidates: Vec<Edge> = board
        .closed_doors_from(position)
        .into_iter()
        .filter(|edge| {
            let far = far_end(*edge, position);
            !mask_holds(mine, far.index()) || priced(far)
        })
        .collect();

    for (i, first) in candidates.iter().enumerate() {
        sets.push(BTreeSet::from([*first]));
        if keys < 2 {
            continue;
        }
        for second in &candidates[i + 1..] {
            let (a, b) = (far_end(*first, position), far_end(*second, position));
            let mut trial = open;
            let (p, q) = first.ends();
            trial[p.index()] |= mask_of(q);
            trial[q.index()] |= mask_of(p);
            if !priced(b) && mask_holds(component(&trial, a), b.index()) {
                // The second key would buy a merge the first already bought,
                // and raises no priced degree.
                continue;
            }
            sets.push(BTreeSet::from([*first, *second]));
        }
    }
    sets
}

/// Is this room one whose connected degree RU prices — an upgrade room at tier
/// 1 or 2? Tier 3 ignores connections entirely and tier 0 upgrades nothing.
fn degree_priced(line: Option<&Line>, tier: Tier) -> bool {
    line == Some(&Line::Upgrade) && matches!(tier.get(), 1 | 2)
}

/// R1-apex's two levels, ordered worst to best.
///
/// The Apex is never a drop room, so 2 of 12 slots are the whole supply of
/// corridors that can ever open it — that scarcity is what R1-apex is about.
/// But the two B slots are not worth the same: one whose component already
/// holds the Apex hands you the Apex the moment the corridor opens, while one
/// with no open A0 corridor yet buys only the *opportunity* to open it later.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum ApexReach {
    /// The corridor buys neither the Apex nor a new way toward it.
    None,
    /// It newly joins B0 or B1 — one of the two slots that can ever open an
    /// Apex corridor — to the room you are standing in.
    Adjacent,
    /// It newly joins your component to one that already holds the Apex.
    Reaches,
}

/// R1-apex's predicate: what this corridor BUYS, not what its far end is.
///
/// `open` is the board **before** this option's doors are applied, and both
/// ends are read against it: the level is the difference the door makes, so a
/// corridor that lands on an Apex slot you can already walk to scores nothing.
///
/// # Why the position is read too
///
/// Measuring the far end alone was POE-248's first cut and it is wrong wherever
/// a corridor is enumerated *inside* its own component — which [`door_sets`]
/// does on purpose, because every corridor out of a tier-1/2 upgrade room
/// raises a degree RU prices. Take A0-B0, B0-C0 and C0-C1 open with C1 a
/// Sanctum of Unity II: from C1 the closed C1-B0 corridor is a **no-op**, B0
/// already being in C1's own component, and yet its far end sits in a component
/// holding the Apex. Scored on the far end it read `Reaches` and outranked
/// C1-B1, which actually merges a new component. Before the split the two tied
/// and R2 picked B1; the split has to keep picking B1, and it does because
/// nothing is bought where nothing changes.
///
/// The same rule bounds the lower level: `Adjacent` is *new* adjacency, so a B
/// slot already inside your component buys none.
///
/// # And why the SUPPLY set still gates both levels
///
/// Only the Apex and the two slots that can ever open a corridor to it count,
/// exactly as before. Dropping that gate — scoring any far end whose component
/// happens to hold the Apex — is a different rule, and walked board 1
/// ([`super::cases::case_1_tombs`]) is the measurement that rejects it: from
/// Tombs (D3) the D2 corridor lands in a ten-slot component that does hold the
/// Apex, and Sebastian played the C2 singleton instead. R1-apex is about the
/// SCARCITY of the two corridors that can ever open the Apex, not about
/// connectivity to it, which is what RV and R2 are for.
fn apex_reach(far: Slot, position: Slot, open: &[SlotMask; 13]) -> ApexReach {
    if far != Slot::APEX && far != Slot::B0 && far != Slot::B1 {
        return ApexReach::None;
    }
    let mine = component(open, position);
    if !mask_holds(mine, Slot::APEX.index())
        && mask_holds(component(open, far), Slot::APEX.index())
    {
        return ApexReach::Reaches;
    }
    if far != Slot::APEX && !mask_holds(mine, far.index()) {
        return ApexReach::Adjacent;
    }
    ApexReach::None
}

pub(super) fn far_end(edge: Edge, from: Slot) -> Slot {
    let (a, b) = edge.ends();
    if a == from {
        b
    } else {
        a
    }
}

// ------------------------------------------------------------------- RV -----

/// RV's verdict on one option.
#[derive(Debug, Clone, PartialEq)]
pub enum RvVerdict {
    /// RV does not apply, or the option satisfies it.
    Allowed(Option<Reason>),
    /// The option strands a valuable room. Surfaced as a labelled gamble with
    /// its EV and its measured risk, never hidden — Sebastian, 2026-08-05:
    /// *"make it as 'choosing the Apex is gamble' info, and system still
    /// favours going down"*.
    Gamble(Reason),
}

/// RV — a valuable room must be reachable, and this outranks everything else.
///
/// It is a **hard constraint layered over the EV ranking**, not something the
/// rollout learns: with pure EV the model picks the Apex on Case 2 — Sebastian's
/// own historical loss — because it rates late recovery above 90%. CVaR-25 did
/// not fix it either, so the disagreement is in the recovery model, not in risk
/// attitude. Product decision, 2026-08-05; revisit against real outcome data.
pub fn rv_verdict(
    board: &BoardState,
    position: Slot,
    becomes: Option<&Line>,
    doors: &BTreeSet<Edge>,
    valuation: &Valuation,
    connectable: bool,
) -> RvVerdict {
    // RV constrains the **passage**, never the kill. With no door set on offer
    // that shortens the walk, there is no passage to constrain and every option
    // is allowed — otherwise the kill Sebastian calls a no-brainer (Case 2's
    // corruption upgrade) lands in `gambles` on a zero-key board while the junk
    // change stays safe, and the advisor recommends changing to junk.
    if !connectable {
        return RvVerdict::Allowed(None);
    }
    let open = board.adjacency();
    let entrance = component(&open, Slot::ENTRANCE);
    if mask_holds(entrance, position.index()) {
        return RvVerdict::Allowed(None);
    }
    let Some(line) = becomes else {
        return RvVerdict::Allowed(None);
    };
    if !valuation.is_target(valuation.tag(line)) {
        return RvVerdict::Allowed(None);
    }

    let before = hops_to(&open, position, entrance);
    let mut trial = open;
    for edge in doors {
        let (a, b) = edge.ends();
        trial[a.index()] |= mask_of(b);
        trial[b.index()] |= mask_of(a);
    }
    let after = hops_to(&trial, position, entrance);
    if shortens(before, after) {
        RvVerdict::Allowed(Some(Reason::Rv {
            line: line.clone(),
            before,
            after,
        }))
    } else {
        RvVerdict::Gamble(Reason::RvGamble {
            line: line.clone(),
            hops: after,
        })
    }
}

/// Whether RV has any opinion to give on this board.
///
/// True when at least one enumerated door set shortens the walk from `position`
/// to the Entrance component. When nothing does — a zero-key incursion, or a
/// room whose every closed corridor leads back into its own cluster — RV cannot
/// be satisfied by any choice, so it must not split the options into safe and
/// risky: the split would be about the kill, which RV never governs.
pub fn rv_connectable(board: &BoardState, position: Slot, sets: &[BTreeSet<Edge>]) -> bool {
    let open = board.adjacency();
    let entrance = component(&open, Slot::ENTRANCE);
    if mask_holds(entrance, position.index()) {
        return false;
    }
    let before = hops_to(&open, position, entrance);
    sets.iter().any(|doors| {
        let mut trial = open;
        for edge in doors {
            let (a, b) = edge.ends();
            trial[a.index()] |= mask_of(b);
            trial[b.index()] |= mask_of(a);
        }
        shortens(before, hops_to(&trial, position, entrance))
    })
}

/// `None` is "no path at all", which must compare as worse than any number.
fn shortens(before: Option<usize>, after: Option<usize>) -> bool {
    match (before, after) {
        (_, None) => false,
        (None, Some(_)) => true,
        (Some(before), Some(after)) => after < before,
    }
}

fn describe_hops(hops: Option<usize>) -> String {
    match hops {
        Some(hops) => hops.to_string(),
        None => "∞".to_string(),
    }
}

/// Hops from `from` to the nearest slot of `target`, over open doors; `None`
/// when no open path exists.
fn hops_to(open: &[SlotMask; 13], from: Slot, target: SlotMask) -> Option<usize> {
    let mut seen = mask_of(from);
    let mut frontier = seen;
    let mut depth = 0;
    while frontier != 0 {
        if frontier & target != 0 {
            return Some(depth);
        }
        let mut next = 0;
        for i in bits(frontier) {
            next |= open[i];
        }
        next &= !seen;
        seen |= next;
        frontier = next;
        depth += 1;
    }
    None
}

// -------------------------------------------------------- the rule score ----

/// The door half of the priority chain, as a lexicographic key. Greater is
/// better.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub struct DoorKey {
    /// A newly purchased Entrance-to-Apex connection, while no Cradle T3
    /// exists after the kill, outranks RV's room count via a 13-slot radix.
    /// RV, generalised past the room you are standing in: how many rooms of a
    /// target line the set newly connects to the Entrance.
    ///
    /// This is what the spec means by *"a merge is worth a key only once a
    /// cluster holds something worth reaching — and at that point it is RV
    /// firing, not R1"*. It is the reason generic cluster-merging ranks below
    /// R2 **while no cluster holds value**, and above everything once one does.
    pub connects_value: u8,
    /// RU: 1 unless the option dilutes a saturated upgrade room. A veto over
    /// everything below it, but not over RV.
    pub ru_ok: u8,
    /// R1-apex, upper level: how many doors of the set newly join the room you
    /// are standing in to a component that already holds the Apex.
    ///
    /// A DIFFERENCE, not a property of the far end: a corridor onto an Apex
    /// slot you can already walk to buys nothing and scores nothing. See
    /// [`apex_reach`].
    ///
    /// It sits **above** RD's count because the redundancy filter can drop the
    /// pair that would have spent both keys: a two-set of junk corridors must
    /// not outrank the one-set that banks the scarcest connectivity on the
    /// board.
    pub r1_apex_reaches: u8,
    /// R1-apex, lower level: how many doors newly join an Apex-adjacent slot
    /// (B0/B1) to your component, on a board where the Apex is not walkable
    /// yet. Same difference rule as [`Self::r1_apex_reaches`].
    ///
    /// Split off [`Self::r1_apex_reaches`] rather than counted with it because
    /// the two are not worth the same, measured on the Lightning Workshop board
    /// (2026-09-03, [`super::cases::case_8_lightning_workshop`]): A0-B0 was
    /// open, so from C1 the B0 corridor *reached* the Apex while the B1
    /// corridor was adjacent to it only. Counted as one flag they tied, and the
    /// keys below decided — R2 prefers the smaller merge, so it took the lone
    /// singleton B1 over B0's two-slot component with the Apex in it, which
    /// Sebastian rejects. Field order is the chain, so reaching must come
    /// first.
    pub r1_apex_adjacent: u8,
    /// RD: how many corridors the set opens.
    ///
    /// A **count**, not a flag: keys are use-it-or-lose-it, so with two of them
    /// the two-door set is the move and a one-door set banks nothing. It sits
    /// above R2 because R2 sums over the set and would otherwise punish
    /// spending the second key.
    pub opens: u8,
    /// R2: negated total size of the components each door joins, so smaller
    /// merges rank higher and a generic 5+5 merge falls below a 5+1 attach.
    pub r2: i32,
    /// RA: the walk the set leaves behind, shorter first — see [`WalkKey`].
    ///
    /// Read after the kill and the set, like RU: a kill that builds a wanted
    /// room in this very slot counts it. Sits below R2 so it can only order
    /// sets that connect the same value and merge the same clusters, and above
    /// the gradient because the gradient is the proxy it replaces — see the
    /// module header.
    pub walk: WalkKey,
    /// R1 gradient: negated best (lowest) row index the set reaches.
    pub r1_gradient: i32,
    /// RS: negated smallest lattice degree among the set's **far** ends.
    pub rs: i32,
}

/// RA, *"faster arrival"*, as a key: [`Walks`] negated, so the shorter walk
/// ranks higher and the derived `Ord` reads the three walks in the module
/// header's order — Entrance → Apex, Entrance → the wanted rooms, the wanted
/// rooms → the Apex. An Apex no open path reaches ranks below every reachable
/// one.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub struct WalkKey {
    /// Negated Entrance → Apex hops; `i32::MIN` while no open path reaches it.
    pub apex: i32,
    /// Negated Σ Entrance → wanted rooms.
    pub targets: i32,
    /// Negated Σ wanted rooms → Apex.
    pub targets_apex: i32,
}

impl WalkKey {
    fn of(walks: &Walks) -> WalkKey {
        WalkKey {
            apex: walks.apex.map_or(i32::MIN, |hops| -(hops as i32)),
            targets: -(walks.targets as i32),
            targets_apex: -(walks.targets_apex as i32),
        }
    }
}

/// The architect half. Greater is better.
///
/// Byte 0 is R4's carve-out **veto** — 0 when the kill would take an upgrade
/// room's only live target out of the drop pool. It is not a tie-break: the
/// ranking reads it above the EV ordering, because on live board 8 the rollout
/// prefers pool removal for R4's own reason and separates the two kills
/// past the noise band. The remaining bytes are the tie-breaks, in precedence
/// order: advances a target line, RT, RC, then R4 or `reroll_until_favourable`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub struct ArchKey(pub [u8; 5]);

impl ArchKey {
    /// Whether R4's carve-out vetoed this kill. See [`ArchKey`]'s byte 0.
    pub fn vetoed(self) -> bool {
        self.0[0] == 0
    }
}

/// Everything the rule layer computed about one option.
#[derive(Debug, Clone)]
pub struct RuleVerdict {
    /// How the door set ranks.
    pub door: DoorKey,
    /// How the kill ranks.
    pub architect: ArchKey,
    /// Every rule that fired, for the overlay to print.
    pub reasons: Vec<Reason>,
}

/// Apply the owner-approved R4 grade limit where both offers are known.
///
/// Only a complete, ranked upgrade/change pair can restrict R4. A missing
/// offer, unknown line or same-kind pair preserves the single-offer rules.
/// Carve-out and reroll reasons also use byte 4, so change that byte only
/// when the verdict actually carries R4 itself.
pub fn limit_r4_by_grade(verdict: &mut RuleVerdict, choices: &[Option<ArchitectChoice>]) {
    let [Some(first), Some(second)] = choices else {
        return;
    };
    let (upgrade, change) = match (first.kind, second.kind) {
        (OfferKind::Upgrade, OfferKind::Change) => (first, second),
        (OfferKind::Change, OfferKind::Upgrade) => (second, first),
        _ => return,
    };
    let rank = |choice: &ArchitectChoice| {
        crate::temple::rooms::LINES.iter()
            .find(|line| line.mechanical_line() == choice.line)
            .map(|line| line.rank().tier)
    };
    let (Some(upgrade), Some(change)) = (rank(upgrade), rank(change)) else {
        return;
    };
    // RankingTier is declared best-first A..E. Position within a letter
    // never changes this gate, nor does the room's chaos valuation.
    if (upgrade as u8).saturating_sub(change as u8) > 1
        && verdict.reasons.contains(&Reason::R4)
    {
        verdict.architect.0[4] = 0;
        verdict.reasons.retain(|reason| *reason != Reason::R4);
    }
}

/// Score one option against the whole chain.
///
/// `keys` is how many opening stones dropped. It is not redundant with `doors`:
/// an empty door set means three different things — no key fell, a key fell
/// with nowhere to spend it, or RU declined every corridor a key could buy —
/// and the overlay must not print the wrong one.
pub fn evaluate_rules(
    board: &BoardState,
    position: Slot,
    architect: Option<&ArchitectChoice>,
    doors: &BTreeSet<Edge>,
    keys: u8,
    profile: &StrategyProfile,
    valuation: &Valuation,
    paired_upgrade: Option<Tier>,
) -> RuleVerdict {
    let mut reasons = Vec::new();
    let open = board.adjacency();

    // -- the door half ----------------------------------------------------
    let mut r1_apex_reaches = 0u8;
    let mut r1_apex_adjacent = 0u8;
    let mut r2_total = 0i32;
    let mut best_row = u8::MAX;
    let mut scarcest = usize::MAX;
    let mut trial = open;
    for edge in doors {
        let (a, b) = edge.ends();
        let far = far_end(*edge, position);
        // `open`, never `trial`: R1-apex asks what the board looked like BEFORE
        // this option's own doors, at both ends — see [`apex_reach`], which
        // reads the position as well as the far slot so a corridor inside its
        // own component scores nothing.
        match apex_reach(far, position, &open) {
            ApexReach::Reaches => r1_apex_reaches += 1,
            ApexReach::Adjacent => r1_apex_adjacent += 1,
            ApexReach::None => {}
        }
        r2_total += component(&trial, a).count_ones() as i32;
        r2_total += component(&trial, b).count_ones() as i32;
        trial[a.index()] |= mask_of(b);
        trial[b.index()] |= mask_of(a);
        best_row = best_row.min(far.row());
        // The **far** end only: the room you are standing in is a constant
        // across every option, so folding its degree in can only mask the
        // difference RS exists to read.
        scarcest = scarcest.min(lattice_degree(far));
    }

    let connected_targets = newly_connected_targets(board, &open, &trial, valuation);
    if connected_targets > 0 {
        reasons.push(Reason::RvMerge {
            rooms: connected_targets as usize,
        });
    }
    // One R1-apex reason per option, reporting the best level the set reached —
    // a two-door set that reaches the Apex on one corridor and is merely
    // adjacent on the other has still reached it.
    if r1_apex_reaches > 0 || r1_apex_adjacent > 0 {
        reasons.push(Reason::R1Apex {
            reaches_apex: r1_apex_reaches > 0,
        });
    }
    // -- RA ---------------------------------------------------------------
    // The board AFTER the kill and the set, the reading RU takes below: a kill
    // that builds a wanted room in this very slot counts it.
    let after = applied(board, position, architect, doors);
    let has_cradle = after.rooms.iter().any(|(line, tier)| {
        *tier == Tier::T3
            && line
                .as_ref()
                .is_some_and(|line| line.key() == crate::temple::rooms::CRADLE_LINE_KEY)
    });
    let connects_apex = !has_cradle
        && !mask_holds(component(&open, Slot::ENTRANCE), Slot::APEX.index())
        && mask_holds(component(&trial, Slot::ENTRANCE), Slot::APEX.index());
    let connects_value = u8::from(connects_apex) * Slot::ALL.len() as u8 + connected_targets;
    let wanted = wanted_rooms(&after, valuation);
    let walks = Walks::measure(&after.adjacency(), &wanted);
    if !doors.is_empty() {
        reasons.push(Reason::Rd);
        reasons.push(Reason::R2 {
            joined: r2_total as usize,
        });
        reasons.push(Reason::FasterArrival {
            apex: walks.apex,
            targets: walks.targets,
            rooms: wanted.len(),
        });
        reasons.push(Reason::R1Gradient { row: best_row });
        reasons.push(Reason::Rs { degree: scarcest });
    } else if let Some(reason) = empty_set_reason(board, position, architect, keys) {
        reasons.push(reason);
    }

    // -- RU ---------------------------------------------------------------
    let ru = ru_violation(board, &after, position, doors);
    if let Some(reason) = &ru {
        reasons.push(reason.clone());
    }

    // -- the architect half -----------------------------------------------
    let architect_key =
        architect_rules(board, position, architect, valuation, profile, paired_upgrade, &mut reasons);

    RuleVerdict {
        door: DoorKey {
            connects_value,
            ru_ok: u8::from(ru.is_none()),
            r1_apex_reaches,
            r1_apex_adjacent,
            opens: doors.len() as u8,
            r2: -r2_total,
            walk: WalkKey::of(&walks),
            r1_gradient: if doors.is_empty() {
                0
            } else {
                -(best_row as i32)
            },
            rs: if doors.is_empty() {
                0
            } else {
                -(scarcest as i32)
            },
        },
        architect: ArchKey(architect_key),
        reasons,
    }
}

/// How many rooms of a target line the door set newly brings into the Entrance
/// component.
///
/// Counts *rooms*, not clusters: a merge that hands the Entrance both a
/// Corruption Chamber and a Gemcutter's Workshop is worth more than one that
/// hands it either alone.
fn newly_connected_targets(
    board: &BoardState,
    before: &[SlotMask; 13],
    after: &[SlotMask; 13],
    valuation: &Valuation,
) -> u8 {
    let was = component(before, Slot::ENTRANCE);
    let now = component(after, Slot::ENTRANCE);
    let gained = now & !was;
    if gained == 0 {
        return 0;
    }
    bits(gained)
        .filter(|i| is_wanted(board, *i, valuation))
        .count() as u8
}

/// The rooms worth walking to: every built room of a line the profile targets.
///
/// Read off whichever board the caller hands over — [`evaluate_rules`] and
/// [`super::convenience::convenience_door`] both pass the board AFTER the
/// kill, so a kill that builds a wanted room in this very slot counts it. The
/// set is the profile's ([`Valuation::is_target`]), never this file's.
pub fn wanted_rooms(board: &BoardState, valuation: &Valuation) -> Vec<Slot> {
    Slot::ALL
        .iter()
        .copied()
        .filter(|slot| is_wanted(board, slot.index(), valuation))
        .collect()
}

/// Whether the slot holds a built room of a target line.
fn is_wanted(board: &BoardState, index: usize, valuation: &Valuation) -> bool {
    let (line, tier) = &board.rooms[index];
    *tier != Tier::T0
        && line
            .as_ref()
            .is_some_and(|line| valuation.is_target(valuation.tag(line)))
}

/// Why this option opens nothing — three different facts, and the overlay must
/// not print "no key dropped" for the other two.
///
/// Ordered by what the player can act on: no key at all, a key with every
/// corridor pointless, and finally RU's own refusal — the only one of the three
/// that is a *choice*.
fn empty_set_reason(
    board: &BoardState,
    position: Slot,
    architect: Option<&ArchitectChoice>,
    keys: u8,
) -> Option<Reason> {
    if keys == 0 {
        return Some(Reason::ZeroKey);
    }
    let spendable: Vec<BTreeSet<Edge>> = door_sets(board, position, keys, architect)
        .into_iter()
        .filter(|set| !set.is_empty())
        .collect();
    if spendable.is_empty() {
        return Some(Reason::NoUsableDoor);
    }
    let mut declined: Option<Slot> = None;
    for set in &spendable {
        let after = applied(board, position, architect, set);
        let Some(Reason::Ru { slot, .. }) = ru_violation(board, &after, position, set) else {
            // One clean corridor exists, so opening nothing is a ranking, not a
            // reason. RD is what puts it last.
            return None;
        };
        declined = declined.or(Some(slot));
    }
    declined.map(|slot| Reason::RuDeclined { slot })
}

/// The board after this option is played, used by the rules that need to see
/// the room the kill *creates* rather than the one it replaces (RU on Case 5).
pub(super) fn applied(
    board: &BoardState,
    position: Slot,
    architect: Option<&ArchitectChoice>,
    doors: &BTreeSet<Edge>,
) -> BoardState {
    let mut after = board.clone();
    if let Some(architect) = architect {
        after.set_room(position, Some(architect.line.clone()), architect.built_tier);
        // The kill is what sets the current room's tier, so the simulated board
        // states it too. No rule reads it today; leaving it at the pre-kill
        // value would make the first one that does read a stale number.
        after.current_tier = Some(architect.built_tier);
    }
    after.doors.extend(doors.iter().copied());
    after
}

/// RU — an upgrade room's connected degree is a resource, and opening a door
/// can spend it.
///
/// The upgrade line picks `k` random targets from its connected neighbours, so
/// a specific target's odds are `min(1, k / degree)`. Below `k` connections
/// every neighbour is hit and a new door is free; at or above `k` a new door
/// turns a certainty into a lottery. In Case 5, Poison Garden
/// changes to Sanctum of Unity II with exactly two connected neighbours, so
/// **do not open a third door**.
pub(super) fn ru_violation(
    before: &BoardState,
    after: &BoardState,
    position: Slot,
    doors: &BTreeSet<Edge>,
) -> Option<Reason> {
    if doors.is_empty() {
        return None;
    }
    let before_open = before.adjacency();
    let after_open = after.adjacency();
    if !mask_holds(component(&before_open, Slot::ENTRANCE), position.index())
        && mask_holds(component(&after_open, Slot::ENTRANCE), position.index())
    {
        return None;
    }
    let neighbours = neighbour_masks();
    for &slot in &Slot::ALL {
        if after.line(slot) != Some(&Line::Upgrade) {
            continue;
        }
        let tier = after.tier(slot).get();
        if tier != 1 && tier != 2 {
            continue; // Temple Nexus III ignores connections entirely.
        }
        let targets = tier as usize;
        let pool = neighbours[slot.index()] & !mask_of(Slot::APEX);
        let was = (before_open[slot.index()] & pool).count_ones() as usize;
        let now = (after_open[slot.index()] & pool).count_ones() as usize;
        if now > was && was >= targets {
            return Some(Reason::Ru {
                slot,
                targets,
                connected: now,
            });
        }
    }
    None
}

/// RC, RT, R4 and `reroll_until_favourable`, in that order of precedence.
fn architect_rules(
    board: &BoardState,
    position: Slot,
    architect: Option<&ArchitectChoice>,
    valuation: &Valuation,
    profile: &StrategyProfile,
    paired_upgrade: Option<Tier>,
    reasons: &mut Vec<Reason>,
) -> [u8; 5] {
    // Byte 0 is the carve-out veto, so "no architect resolved" must read as
    // *not vetoed* rather than as the worst kill on the board.
    let Some(architect) = architect else {
        return [1, 0, 0, 0, 0];
    };
    let mut key = [1u8, 0, 0, 0, 0];

    let advances = valuation.is_target(valuation.tag(&architect.line));
    if advances {
        key[1] = 1;
        reasons.push(Reason::AdvancesTarget {
            line: architect.line.clone(),
        });
    }

    let board_has_target = Slot::ALL.iter().any(|s| {
        board.tier(*s) != Tier::T0
            && board
                .line(*s)
                .is_some_and(|line| valuation.is_target(valuation.tag(line)))
    });

    // RT — while nothing valuable exists, the upgrade line's neighbours are all
    // still in the drop pool, so any of them may become the thing it upgrades.
    // Once a valuable room exists, placement becomes deliberate.
    if !board_has_target && architect.line == Line::Upgrade {
        key[2] = 1;
        reasons.push(Reason::Rt);
    }

    // RC compares the change after a shrine lift with the panel's resolved
    // upgrade. The board may carry T0 for an unread room, so it cannot supply
    // the reference tier. See facts::landing_tier.
    let upgrader = neighbouring_upgrader(board, position);
    if let Some(upgrader) = upgrader {
        if architect.kind == OfferKind::Change
            && paired_upgrade.is_some_and(|upgrade| {
                (architect.built_tier.get() + 1).min(Tier::MAX_VALUE) >= upgrade.get()
            })
        {
            key[3] = 1;
            reasons.push(Reason::Rc { upgrader });
        }
    }

    // R4 vs reroll_until_favourable — mutually exclusive by construction: the
    // reroll flag only speaks while no favourable line exists, which is exactly
    // when the spec hands the decision to it instead of R4.
    if profile.reroll_until_favourable && !board_has_target {
        if architect.kind == OfferKind::Change {
            key[4] = 1;
            reasons.push(Reason::RerollUntilFavourable);
        }
    } else if !advances && board.remaining > 1 {
        // The panel budget includes this incursion: Sim::rollout_from spends
        // it before drawing again. Pool removal and its carve-out have no
        // future draw to affect at remaining <= 1 (0 also means unread).
        // facts::landing_tier has already resolved whether the kill removes
        // the slot from future draws.
        let leaves_pool = architect.built_tier == Tier::T3;
        let carve_out = profile
            .r4_keep_upgrade_targets
            .then(|| live_upgrade_target(board, position))
            .flatten();
        match carve_out {
            // A **veto**, not a tie-break. On live board 8 the rollout prefers
            // pool removal for R4's own reason and separates the two
            // kills past the noise band, so a tie-break inside that band would
            // never fire and the advisor would recommend destroying the
            // Sanctum's only live target. A kill that builds a target line is
            // never vetoed — an upgrade to Locus or Doryani outranks any pool
            // argument.
            Some(upgrader) => {
                if leaves_pool {
                    key[0] = 0;
                    reasons.push(Reason::R4CarveOutVeto { upgrader });
                } else {
                    key[4] = 1;
                    reasons.push(Reason::R4PoolCarveOut { upgrader });
                }
            }
            None => {
                if leaves_pool {
                    key[4] = 1;
                    reasons.push(Reason::R4);
                }
            }
        }
    }

    key
}

/// An adjacent upgrade room that will supply this slot a tier: tiers 1–2 need
/// an open corridor, tier 3 (Temple Nexus) does not.
fn neighbouring_upgrader(board: &BoardState, slot: Slot) -> Option<Slot> {
    let open = board.adjacency();
    bits(neighbour_masks()[slot.index()])
        .map(|i| Slot::ALL[i])
        .find(|n| {
            board.line(*n) == Some(&Line::Upgrade)
                && board.tier(*n) != Tier::T0
                && (board.tier(*n) == Tier::T3 || mask_holds(open[slot.index()], n.index()))
        })
}

/// R4's carve-out condition: an adjacent tier-1/2 upgrade room that can still
/// hit this slot, and whose pick on it is a certainty rather than a lottery
/// ticket.
///
/// Three gates:
///
/// - the slot must be liftable at all — tier 0 wastes the pick and tier 3
///   cannot be lifted, so neither is worth keeping in the drop pool for;
/// - the upgrade room must reach it through an **open corridor**;
/// - its picks must be **unsaturated** — at most as many connected neighbours
///   as picks, so this slot is certain to be lifted. A shrine whose pick is
///   already a lottery is not a synergy worth spending a drop-pool slot on,
///   and RU is the rule that keeps it that way.
///
/// A tier-3 upgrade room (Temple Nexus) never qualifies: it lifts every
/// adjacent room, so no single slot is a scarce pick it could lose, and the
/// rollout already prices its +1 on whatever the kill builds. Vetoing on it
/// overrode a better kill on live board 5. [`neighbouring_upgrader`] (RC) still
/// counts it — there it really does supply the tier.
fn live_upgrade_target(board: &BoardState, slot: Slot) -> Option<Slot> {
    if board.tier(slot) != Tier::T1 && board.tier(slot) != Tier::T2 {
        return None;
    }
    let open = board.adjacency();
    let neighbours = neighbour_masks();
    bits(neighbours[slot.index()])
        .map(|i| Slot::ALL[i])
        .find(|n| {
            if board.line(*n) != Some(&Line::Upgrade) {
                return false;
            }
            let picks = board.tier(*n).get();
            if picks == 0 || picks == 3 || !mask_holds(open[slot.index()], n.index()) {
                return false;
            }
            let pool = neighbours[n.index()] & !mask_of(Slot::APEX);
            (open[n.index()] & pool).count_ones() as usize <= picks as usize
        })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::temple::lattice::Slot::*;
    use crate::temple::rooms::{OfferKind, CRADLE_LINE_KEY};
    use crate::temple::strategy::Tier;

    use super::super::rollout::Valuation;
    use super::super::state::BoardState;

    fn rush() -> StrategyProfile {
        StrategyProfile::cradle_apex()
    }

    /// The Rush with R4's carve-out on — it ships off, so a test of the carve-out
    /// turns it on itself.
    fn with_carve_out() -> StrategyProfile {
        let mut profile = rush();
        profile.r4_keep_upgrade_targets = true;
        profile
    }

    fn board(rooms: &[(Slot, &str, u8)], doors: &[(Slot, Slot)]) -> BoardState {
        let mut state = BoardState::empty();
        state.remaining = 5;
        for (slot, key, tier) in rooms {
            let line = (!key.is_empty()).then(|| Line::named(key));
            state.set_room(*slot, line, Tier::new(*tier).expect("0..=3"));
        }
        state.doors = doors.iter().map(|(a, b)| Edge::new(*a, *b)).collect();
        state
    }

    fn choice(kind: OfferKind, key: &str, tier: u8) -> ArchitectChoice {
        ArchitectChoice {
            offer_index: 0,
            architect_name: "Ticaba".to_string(),
            kind,
            line: Line::named(key),
            built_tier: Tier::new(tier).expect("0..=3"),
            display_name: "test room",
        }
    }

    fn verdict(
        state: &BoardState,
        position: Slot,
        architect: Option<&ArchitectChoice>,
        doors: &[(Slot, Slot)],
    ) -> RuleVerdict {
        let paired_upgrade = architect
            .filter(|a| a.kind == OfferKind::Upgrade)
            .map(|a| a.built_tier);
        verdict_with(state, position, architect, doors, 1, &rush(), paired_upgrade)
    }

    fn verdict_with(
        state: &BoardState,
        position: Slot,
        architect: Option<&ArchitectChoice>,
        doors: &[(Slot, Slot)],
        keys: u8,
        profile: &StrategyProfile,
        paired_upgrade: Option<Tier>,
    ) -> RuleVerdict {
        let doors: BTreeSet<Edge> = doors.iter().map(|(a, b)| Edge::new(*a, *b)).collect();
        evaluate_rules(
            state,
            position,
            architect,
            &doors,
            keys,
            profile,
            &Valuation::for_profile(&rush()),
            paired_upgrade,
        )
    }

    fn far(sets: &[BTreeSet<Edge>], from: Slot) -> Vec<Vec<Slot>> {
        sets.iter()
            .map(|set| {
                set.iter()
                    .map(|e| {
                        let (a, b) = e.ends();
                        if a == from {
                            b
                        } else {
                            a
                        }
                    })
                    .collect()
            })
            .collect()
    }

    mod keep_critical {
        use super::*;
        use crate::temple::strategy::Consolidation;

        // Silent consequence: RC ranks against an unread room's T0 stand-in
        // and promotes a change that cannot catch the resolved upgrade.
        #[test]
        fn rc_compares_with_the_paired_resolved_upgrade() {
            for (option, current, printed_upgrade, want_change, want_upgrade, want_rc) in [
                (Consolidation::NonResidentExtraTier, None, "Armoury", Tier::T1, Tier::T3, false),
                (Consolidation::ResidentCarry, Some(Tier::T1), "Armoury", Tier::T2, Tier::T2, true),
            ] {
                let mut state = board(&[(C1, "upgrade", 1)], &[(C1, D1), (D1, E1)]);
                state.position = Some(D1);
                state.current_tier = current;
                if let Some(tier) = current {
                    state.set_room(D1, Some(Line::named("chamber_of_iron")), tier);
                }
                let resolved = |printed, kind| match crate::temple::rooms::resolve_offer_for(
                    printed, kind, current, option,
                ) {
                    crate::temple::rooms::OfferResolution::Built(built) => built,
                    other => panic!("expected resolved offer: {other:?}"),
                };
                let upgrade = resolved(printed_upgrade, OfferKind::Upgrade);
                let change = resolved("Storage Room", OfferKind::Change);
                assert_eq!((change.built_tier, upgrade.built_tier), (want_change, want_upgrade));
                let architect = ArchitectChoice {
                    offer_index: 1,
                    architect_name: "Ticaba".into(),
                    kind: OfferKind::Change,
                    line: change.line.mechanical_line(),
                    built_tier: change.built_tier,
                    display_name: change.display_name,
                };
                let profile = rush();
                let valuation = Valuation::for_profile(&profile);
                let verdict = evaluate_rules(&state, D1, Some(&architect),
                    &BTreeSet::new(), 0, &profile, &valuation, Some(upgrade.built_tier));
                assert_eq!(verdict.reasons.iter().any(|r| matches!(r, Reason::Rc { .. })), want_rc);
                assert_eq!(verdict.architect.0[3], u8::from(want_rc));
            }
        }
    }

    // ------------------------------------------------------- enumeration --

    // A corridor whose endpoints already share a component cannot change
    // reachability, so it is exactly equal to opening nothing. It was polluting
    // the prototype's rankings until 2026-08-07.
    #[test]
    fn a_corridor_between_two_rooms_of_one_component_is_never_offered() {
        // C1-D1 is closed, but C1 and D1 are already one component by way of
        // D2 — so opening it cannot change reachability. C1-B0 can.
        let state = board(&[], &[(C1, D2), (D1, D2)]);
        let offered = far(&door_sets(&state, C1, 1, None), C1);
        assert!(
            !offered.contains(&vec![D1]),
            "pointless corridor offered: {offered:?}"
        );
        assert!(
            offered.contains(&vec![B0]),
            "a corridor that does change a component must survive: {offered:?}"
        );
    }

    // The empty set is always legal — RU makes it optimal, and a zero-key
    // incursion makes it the only move.
    #[test]
    fn opening_nothing_is_always_among_the_legal_sets() {
        assert_eq!(door_sets(&board(&[], &[]), C1, 0, None), vec![BTreeSet::new()]);
        assert!(door_sets(&board(&[], &[]), C1, 2, None).contains(&BTreeSet::new()));
    }

    // With two keys the sets grow to pairs; with one they never do.
    #[test]
    fn the_key_count_caps_the_size_of_a_door_set() {
        let state = board(&[], &[]);
        assert!(door_sets(&state, C1, 1, None).iter().all(|set| set.len() <= 1));
        assert!(door_sets(&state, C1, 2, None).iter().any(|set| set.len() == 2));
    }

    // Two keys into the same component buy one merge, so the pair is dropped.
    #[test]
    fn a_pair_of_doors_into_one_component_is_dropped_as_redundant() {
        // D1 and D2 are joined to each other, so C1-D1 plus C1-D2 is one merge.
        let state = board(&[], &[(D1, D2)]);
        let offered = far(&door_sets(&state, C1, 2, None), C1);
        for set in &offered {
            assert!(
                !(set.contains(&D1) && set.contains(&D2)),
                "redundant pair offered: {set:?}"
            );
        }
        // The same two keys spent on genuinely separate merges survive.
        assert!(
            offered.contains(&vec![B0, D1]),
            "two distinct merges must still be offered: {offered:?}"
        );
    }

    // RU prices a tier-1/2 upgrade room's connected degree, so a corridor that
    // raises it is a real move even when both ends already share a component.
    #[test]
    fn a_same_component_corridor_into_an_unsaturated_upgrade_room_is_offered() {
        // D1 is Sanctum of Unity II: tier 2, one open corridor (D1-D2), so a
        // second connection buys it a second *certain* target. C1-D1 changes no
        // component, but it is that second connection.
        let state = board(&[(D1, "upgrade", 2)], &[(C1, D2), (D1, D2)]);
        let offered = far(&door_sets(&state, C1, 1, None), C1);
        assert!(
            offered.contains(&vec![D1]),
            "degree-raising corridor not offered: {offered:?}"
        );
    }

    // The kill can make the CURRENT room the degree-priced one — Case 5's
    // shape — and then every corridor from here changes what RU sees.
    #[test]
    fn corridors_from_a_room_the_kill_makes_an_upgrade_room_are_offered() {
        let state = board(&[], &[(C1, D2), (D1, D2)]);
        let kill = choice(OfferKind::Change, "upgrade", 2);
        let offered = far(&door_sets(&state, C1, 1, Some(&kill)), C1);
        assert!(
            offered.contains(&vec![D1]),
            "corridor from the killed room not offered: {offered:?}"
        );
    }

    // Key 1 on a merge plus key 2 on upgrade degree is two real purchases, not
    // a redundant pair.
    #[test]
    fn a_merge_plus_a_degree_raising_corridor_survives_as_a_pair() {
        let state = board(&[(D1, "upgrade", 2)], &[(C1, D2), (D1, D2)]);
        let offered = far(&door_sets(&state, C1, 2, None), C1);
        assert!(
            offered
                .iter()
                .any(|set| set.contains(&B0) && set.contains(&D1)),
            "merge + degree pair dropped as redundant: {offered:?}"
        );
    }

    // Case 5's real explanation: the keys were declined by RU, not unusable.
    #[test]
    fn keys_declined_by_ru_read_ru_declined_not_no_usable_door() {
        // Every closed corridor from C1 stays inside its own component, and the
        // kill makes C1 a Sanctum II already saturated at two connections — so
        // every enumerable door is an RU violation, and the honest reason for
        // opening nothing is RU's refusal.
        let state = board(
            &[],
            &[(C1, D1), (C1, D2), (C0, D1), (B0, C0), (B1, C2), (C2, D2)],
        );
        let kill = choice(OfferKind::Change, "upgrade", 2);
        assert_eq!(
            empty_set_reason(&state, C1, Some(&kill), 1),
            Some(Reason::RuDeclined { slot: C1 })
        );
    }

    // --------------------------------------------------------------- RV ---

    // RV does not apply while the room you are standing in is already
    // connected: it protects a *stranded* valuable room.
    #[test]
    fn rv_is_silent_while_the_current_room_is_in_the_entrance_component() {
        let state = board(&[(D1, CRADLE_LINE_KEY, 1)], &[(D1, E1)]);
        let doors = BTreeSet::from([Edge::new(D1, C1)]);
        let verdict = rv_verdict(
            &state,
            D1,
            Some(&Line::named(CRADLE_LINE_KEY)),
            &doors,
            &Valuation::for_profile(&rush()),
            true,
        );
        assert_eq!(verdict, RvVerdict::Allowed(None));
    }

    // A stranded valuable room's connection is the scarcest opportunity on the
    // board: you only get to open its doors while standing in it.
    #[test]
    fn rv_keeps_only_the_doors_that_shorten_the_walk_to_the_entrance() {
        // B1 holds a tier-1 Cradle-line room and is stranded; C1 leads to the
        // Entrance side, A0 (the Apex) leads nowhere.
        let state = board(&[(B1, CRADLE_LINE_KEY, 1)], &[(C1, D1), (D1, E1)]);
        let valuation = Valuation::for_profile(&rush());
        let down = rv_verdict(
            &state,
            B1,
            Some(&Line::named(CRADLE_LINE_KEY)),
            &BTreeSet::from([Edge::new(B1, C1)]),
            &valuation,
            true,
        );
        assert!(matches!(
            down,
            RvVerdict::Allowed(Some(Reason::Rv {
                before: None,
                after: Some(1),
                ..
            }))
        ));
        let apex = rv_verdict(
            &state,
            B1,
            Some(&Line::named(CRADLE_LINE_KEY)),
            &BTreeSet::from([Edge::new(B1, A0)]),
            &valuation,
            true,
        );
        assert!(matches!(apex, RvVerdict::Gamble(Reason::RvGamble { .. })));
    }

    // RV constrains the passage, never the kill: with no door set on offer that
    // shortens the walk, the same Apex door stops being a gamble, because
    // declining it buys the stranded room nothing either.
    #[test]
    fn rv_has_no_opinion_when_no_door_set_can_shorten_the_walk() {
        let state = board(&[(B1, CRADLE_LINE_KEY, 1)], &[(C1, D1), (D1, E1)]);
        let apex = rv_verdict(
            &state,
            B1,
            Some(&Line::named(CRADLE_LINE_KEY)),
            &BTreeSet::from([Edge::new(B1, A0)]),
            &Valuation::for_profile(&rush()),
            false,
        );
        assert_eq!(apex, RvVerdict::Allowed(None));
    }

    // The gate itself: a zero-key incursion offers only the empty set, which can
    // never shorten anything, while one key onto a connecting corridor can.
    #[test]
    fn rv_is_connectable_only_while_some_enumerated_set_shortens_the_walk() {
        let state = board(&[(B1, "corruption", 1)], &[(C1, D1), (D1, E1)]);
        assert!(!rv_connectable(&state, B1, &door_sets(&state, B1, 0, None)));
        assert!(rv_connectable(&state, B1, &door_sets(&state, B1, 1, None)));

        // Every closed corridor from B1 leads back into B1's own cluster, so a
        // key buys nothing and RV again has no opinion.
        let boxed_in = board(
            &[(B1, "corruption", 1)],
            &[(B1, C1), (C1, C2), (B0, C1), (A0, B0)],
        );
        assert!(!rv_connectable(&boxed_in, B1, &door_sets(&boxed_in, B1, 1, None)));
    }

    // Changing the room to something worthless destroys it yourself, so RV has
    // nothing left to protect and the option is not a gamble.
    #[test]
    fn rv_is_silent_when_the_kill_does_not_build_a_target_line() {
        let state = board(&[(B1, CRADLE_LINE_KEY, 1)], &[(C1, D1), (D1, E1)]);
        let verdict = rv_verdict(
            &state,
            B1,
            Some(&Line::named("glittering_halls")),
            &BTreeSet::from([Edge::new(B1, A0)]),
            &Valuation::for_profile(&rush()),
            true,
        );
        assert_eq!(verdict, RvVerdict::Allowed(None));
    }

    // ------------------------------------------------------- the ordering --

    // The chain's shape, asserted directly on the key so a reordering of the
    // fields fails here rather than silently changing a board's advice.
    #[test]
    fn the_door_key_orders_rv_above_ru_above_r1_apex_above_rd() {
        let base = DoorKey {
            connects_value: 0,
            ru_ok: 1,
            r1_apex_reaches: 0,
            r1_apex_adjacent: 0,
            opens: 1,
            r2: -4,
            walk: WalkKey {
                apex: -4,
                targets: -3,
                targets_apex: -1,
            },
            r1_gradient: -2,
            rs: -3,
        };
        let rv = DoorKey {
            connects_value: 1,
            ru_ok: 0,
            r1_apex_reaches: 0,
            r1_apex_adjacent: 0,
            opens: 0,
            r2: -99,
            walk: WalkKey {
                apex: i32::MIN,
                targets: -9,
                targets_apex: -9,
            },
            r1_gradient: -9,
            rs: -9,
        };
        assert!(rv > base, "RV outranks every scarcity rule, RU included");
        let diluting = DoorKey {
            ru_ok: 0,
            r1_apex_reaches: 9,
            ..base
        };
        assert!(base > diluting, "RU vetoes an Apex door that dilutes a shrine");
        let nothing = DoorKey { opens: 0, r2: 0, r1_gradient: 0, rs: 0, ..base };
        assert!(base > nothing, "RD: opening something beats opening nothing");
        let arrives_faster = DoorKey {
            walk: WalkKey {
                apex: -3,
                ..base.walk
            },
            r1_gradient: -9,
            rs: -9,
            ..base
        };
        assert!(
            arrives_faster > base,
            "RA: the shorter Entrance → Apex walk beats the higher row and the scarcer slot"
        );
        let bigger_merge = DoorKey {
            r2: -9,
            walk: WalkKey {
                apex: -1,
                targets: 0,
                targets_apex: 0,
            },
            ..base
        };
        assert!(
            base > bigger_merge,
            "RA never overrides R2: the smaller merge wins whatever walk it leaves"
        );
        let apex_unreachable = DoorKey {
            walk: WalkKey {
                apex: i32::MIN,
                targets: 0,
                targets_apex: 0,
            },
            ..base
        };
        assert!(
            base > apex_unreachable,
            "RA: an Apex some open path reaches beats one none does, whatever the sums"
        );
        let both_keys = DoorKey { opens: 2, r2: -20, ..base };
        assert!(both_keys > base, "keys are use-it-or-lose-it");
        // The redundancy filter can drop the pair that would have spent both
        // keys, so the two-key set on offer is sometimes two junk corridors.
        let apex_one_key = DoorKey { r1_apex_adjacent: 1, ..base };
        assert!(
            apex_one_key > both_keys,
            "one key on the Apex corridor beats two keys on corridors that are \
             not scarce"
        );
        // POE-248: the two levels are two fields, reaching first, so the chain
        // never has to fall through to R2 to separate them.
        let reaches = DoorKey { r1_apex_reaches: 1, ..base };
        assert!(
            reaches > apex_one_key,
            "a corridor onto the Apex's own component outranks one that is only \
             Apex-adjacent"
        );
    }

    // POE-248's bug, at the key. A0-B0 is open, so from C1 the B0 corridor
    // lands on a slot already wired to the Apex while the B1 corridor lands on
    // a lone singleton. R2 prefers B1 — it merges 1 + 1 against B0's 1 + 2 — so
    // this only holds because reaching ranks ABOVE the merge size.
    #[test]
    fn a_corridor_into_the_apexs_own_component_outranks_a_merely_apex_adjacent_one() {
        let state = board(&[], &[(A0, B0), (C1, C2), (C2, D2), (D2, E1)]);
        let reaching = verdict(&state, C1, None, &[(C1, B0)]);
        let adjacent = verdict(&state, C1, None, &[(C1, B1)]);
        let levels = |key: &DoorKey| (key.r1_apex_reaches, key.r1_apex_adjacent);
        assert_eq!(
            levels(&reaching.door),
            (1, 0),
            "B0 is wired to the Apex: {:?}",
            reaching.door
        );
        assert_eq!(
            levels(&adjacent.door),
            (0, 1),
            "B1 is Apex-adjacent only: {:?}",
            adjacent.door
        );
        assert!(
            adjacent.door.r2 > reaching.door.r2,
            "precondition: R2 prefers the singleton B1, so it cannot be what \
             decides this — {:?} against {:?}",
            adjacent.door,
            reaching.door
        );
        assert!(
            reaching.door > adjacent.door,
            "B0 reaches the Apex and must outrank B1: {:?} against {:?}",
            reaching.door,
            adjacent.door
        );
        let apex_reason = |v: &RuleVerdict| {
            v.reasons
                .iter()
                .find_map(|r| match r {
                    Reason::R1Apex { reaches_apex } => Some(*reaches_apex),
                    _ => None,
                })
                .expect("both corridors touch an Apex slot, so R1-apex speaks")
        };
        assert!(
            apex_reason(&reaching),
            "and the overlay must say the far slot is already connected: {:?}",
            reaching.reasons
        );
        assert!(
            !apex_reason(&adjacent),
            "while B1's reason stays the adjacency one: {:?}",
            adjacent.reasons
        );
    }

    // The lower level still fires: an Apex-adjacent slot with no A0 corridor
    // open is scarcer than any slot that can never open one.
    #[test]
    fn an_apex_adjacent_corridor_outranks_one_that_touches_neither_the_apex_nor_its_slots() {
        let state = board(&[], &[(C1, C2), (C2, D2), (D2, E1)]);
        let adjacent = verdict(&state, C1, None, &[(C1, B1)]);
        let neither = verdict(&state, C1, None, &[(C1, C0)]);
        assert_eq!(
            adjacent.door.r1_apex_adjacent, 1,
            "B1 can still open an Apex corridor: {:?}",
            adjacent.door
        );
        assert_eq!(
            neither.door.r1_apex_adjacent, 0,
            "C0 never can: {:?}",
            neither.door
        );
        assert_eq!(
            adjacent.door.r2, neither.door.r2,
            "precondition: both attach one singleton, so R2 cannot decide this"
        );
        assert!(
            adjacent.door > neither.door,
            "the Apex-adjacent corridor is the scarcer one, and R1-apex says so \
             before the row gradient is ever read: {:?} against {:?}",
            adjacent.door,
            neither.door
        );
    }

    // RA. The Corruption Chamber board (2026-09-09, `cases::case_9`): the Apex
    // is already in C1's own cluster and both C0 and D1 sit in the Entrance
    // cluster, so the two corridors connect the same value and merge the same
    // two clusters. Through Banquet Hall (C0) the Entrance is seven hops from
    // the Apex, through Strongbox Chamber (D1) five — and the row gradient,
    // left to decide, takes C0 for being one row higher.
    #[test]
    fn with_the_merge_tied_the_corridor_that_arrives_faster_outranks_the_higher_row() {
        let state = board(
            &[(C1, "corruption", 1)],
            &[(A0, B1), (B1, C1), (C0, D0), (D0, D1), (D1, E0), (E0, E1)],
        );
        let middle = verdict(&state, C1, None, &[(C1, D1)]);
        let side = verdict(&state, C1, None, &[(C0, C1)]);
        assert_eq!(
            (middle.door.connects_value, middle.door.r2),
            (side.door.connects_value, side.door.r2),
            "precondition: both corridors connect the same value and merge the same clusters"
        );
        assert!(
            side.door.r1_gradient > middle.door.r1_gradient,
            "precondition: the row gradient alone prefers Banquet Hall: {:?} against {:?}",
            side.door,
            middle.door
        );
        assert!(
            middle.door > side.door,
            "RA: the corridor that arrives faster wins before the row is read: {:?} against {:?}",
            middle.door,
            side.door
        );
    }

    // The same two corridors, and what the overlay prints for each: the walk
    // the set leaves behind, measured on the board AFTER it — Entrance → Apex,
    // then Entrance → the one wanted room, the Chamber itself.
    #[test]
    fn a_keyed_set_prints_the_walk_it_leaves_from_the_entrance() {
        let state = board(
            &[(C1, CRADLE_LINE_KEY, 1)],
            &[(A0, B1), (B1, C1), (C0, D0), (D0, D1), (D1, E0), (E0, E1)],
        );
        let arrival = |doors: &[(Slot, Slot)]| {
            verdict(&state, C1, None, doors)
                .reasons
                .into_iter()
                .find_map(|r| match r {
                    Reason::FasterArrival {
                        apex,
                        targets,
                        rooms,
                    } => Some((apex, targets, rooms)),
                    _ => None,
                })
        };
        assert_eq!(
            arrival(&[(C1, D1)]),
            Some((Some(5), 3, 1)),
            "through Strongbox Chamber: E1, E0, D1, C1, B1, A0"
        );
        assert_eq!(
            arrival(&[(C0, C1)]),
            Some((Some(7), 5, 1)),
            "through Banquet Hall: E1, E0, D1, D0, C0, C1, B1, A0"
        );
        assert_eq!(
            arrival(&[]),
            None,
            "an empty set opens no walk, and prints its own reason instead"
        );
    }

    // The regression the far-end-only version of `apex_reach` shipped with, and
    // the reason the predicate reads the POSITION too.
    //
    // `door_sets` deliberately keeps a corridor whose far end is already in your
    // own component when the position is a tier-1/2 upgrade room, because every
    // corridor out of one raises a degree RU prices. So on this board — A0-B0,
    // B0-C0 and C0-C1 open, C1 a Sanctum of Unity II — C1-B0 is enumerated and
    // is a NO-OP: B0 is already reachable. Scored on its far end alone it read
    // `Reaches` and beat C1-B1, which merges a genuinely new component.
    #[test]
    fn a_corridor_inside_its_own_component_buys_no_apex_and_ranks_below_one_that_does() {
        let state = board(&[(C1, "upgrade", 2)], &[(A0, B0), (B0, C0), (C0, C1)]);
        // Precondition: the no-op corridor is on offer at all. Without the
        // upgrade room under the player `door_sets` would filter it out and the
        // bug would be unreachable from here.
        let offered = door_sets(&state, C1, 1, None);
        assert!(
            offered.iter().any(|set| set.contains(&Edge::new(C1, B0))),
            "the same-component corridor must still be enumerated: {offered:?}"
        );

        let no_op = verdict(&state, C1, None, &[(C1, B0)]);
        let merge = verdict(&state, C1, None, &[(C1, B1)]);

        let levels = |key: &DoorKey| (key.r1_apex_reaches, key.r1_apex_adjacent);
        assert_eq!(
            levels(&no_op.door),
            (0, 0),
            "B0 is already in C1's component, so this door buys nothing: {:?}",
            no_op.door
        );
        assert_eq!(
            levels(&merge.door),
            (0, 1),
            "B1 is a new Apex-adjacent slot, and the Apex itself is already \
             walkable from C1, so this is adjacency and not reach: {:?}",
            merge.door
        );
        assert!(
            merge.door > no_op.door,
            "the door that changes the board must outrank the one that does \
             not: {:?} against {:?}",
            merge.door,
            no_op.door
        );
        assert!(
            no_op
                .reasons
                .iter()
                .all(|r| !matches!(r, Reason::R1Apex { .. })),
            "and R1-apex must not claim credit for a no-op: {:?}",
            no_op.reasons
        );
    }

    // R2 sums the components each door joins, so a generic 5+5 merge scores
    // worse than attaching a singleton — no second mechanism needed.
    #[test]
    fn r2_ranks_a_generic_merge_below_a_singleton_attach() {
        let state = board(
            &[],
            &[(B0, C0), (C0, D0), (D0, E0), (D1, E1), (E1, E2)],
        );
        let singleton = verdict(&state, D3, None, &[(D3, C2)]);
        let merge = verdict(&state, D3, None, &[(D3, E2)]);
        assert!(
            singleton.door > merge.door,
            "singleton {:?} should outrank merge {:?}",
            singleton.door,
            merge.door
        );
        assert_eq!(singleton.door.r2, -2, "two singletons");
        assert_eq!(merge.door.r2, -4, "one room into a three-room cluster");
    }

    // RS reads the corridor's **far** end. The room you are standing in is the
    // same for every option, so folding its degree in can only mask the
    // difference — C2 has four lattice neighbours and would cap both of these
    // at -4.
    #[test]
    fn rs_scores_the_far_end_of_the_corridor_not_the_room_you_stand_in() {
        let state = board(&[], &[]);
        let scarce = verdict(&state, C2, None, &[(C2, D3)]);
        let common = verdict(&state, C2, None, &[(C2, D2)]);
        assert_eq!(scarce.door.rs, -3, "D3 has three lattice neighbours");
        assert_eq!(common.door.rs, -6, "D2 has six");
        assert!(
            scarce.door.rs > common.door.rs,
            "the scarcer far end wins: {:?} vs {:?}",
            scarce.door,
            common.door
        );
    }

    // --------------------------------------------------------------- RU ---

    // Below `k` connections every neighbour is hit, so a new door is free.
    #[test]
    fn ru_is_silent_while_a_shrine_has_fewer_connections_than_picks() {
        // Sanctum of Unity II takes two targets and has one connection.
        let state = board(&[(C1, "upgrade", 2), (C0, "gem", 2)], &[(C0, C1)]);
        let verdict = verdict(&state, D1, None, &[(D1, C1)]);
        assert_eq!(verdict.door.ru_ok, 1);
    }

    // At or above `k` a new door turns a certainty into a lottery.
    #[test]
    fn ru_vetoes_a_door_that_pushes_a_shrine_past_its_pick_count() {
        let state = board(&[(C1, "upgrade", 1), (C0, "gem", 2)], &[(C0, C1)]);
        let verdict = verdict(&state, D1, None, &[(D1, C1)]);
        assert_eq!(verdict.door.ru_ok, 0);
        assert!(verdict.reasons.iter().any(|r| matches!(
            r,
            Reason::Ru {
                slot: C1,
                targets: 1,
                connected: 2
            }
        )));
    }

    // The Temple Nexus ignores connections entirely, so nothing dilutes it.
    #[test]
    fn ru_is_silent_for_a_temple_nexus() {
        let state = board(&[(C1, "upgrade", 3), (C0, "gem", 2)], &[(C0, C1)]);
        assert_eq!(verdict(&state, D1, None, &[(D1, C1)]).door.ru_ok, 1);
    }

    // RU must see the room the kill *creates*, not the one it replaces — that
    // is the whole of Case 5.
    #[test]
    fn ru_sees_the_shrine_the_architect_is_about_to_build() {
        // C0 is a Poison Garden with two connected neighbours; changing it
        // yields Sanctum of Unity II, whose two picks are then certainties.
        let state = board(
            &[(C0, "toxic_grove", 1), (C1, "gem", 2), (D0, "junk", 1)],
            &[(C0, C1), (C0, D0)],
        );
        let sanctum = choice(OfferKind::Change, "upgrade", 2);
        assert_eq!(
            verdict(&state, C0, Some(&sanctum), &[(C0, B0)]).door.ru_ok,
            0,
            "a third connection turns 2-of-2 into 2-of-3"
        );
        let junk = choice(OfferKind::Change, "museum_of_artefacts", 2);
        assert_eq!(
            verdict(&state, C0, Some(&junk), &[(C0, B0)]).door.ru_ok,
            1,
            "without the Sanctum there is nothing to dilute"
        );
    }

    // -------------------------------------------- opening nothing, why ---

    // Three different facts share one empty door set, and the overlay must not
    // print "no key dropped" for the other two.
    #[test]
    fn no_key_dropped_is_told_apart_from_a_key_with_nowhere_to_spend_it() {
        // Every closed corridor from B1 leads back into B1's own cluster.
        let boxed_in = board(&[], &[(B1, C1), (C1, C2), (B0, C1), (A0, B0)]);
        let none = verdict_with(&boxed_in, B1, None, &[], 0, &rush(), None);
        assert!(
            none.reasons.contains(&Reason::ZeroKey),
            "no key dropped: {:?}",
            none.reasons
        );
        let one = verdict_with(&boxed_in, B1, None, &[], 1, &rush(), None);
        assert!(
            one.reasons.contains(&Reason::NoUsableDoor),
            "a key fell but every corridor is pointless: {:?}",
            one.reasons
        );
        assert!(!one.reasons.contains(&Reason::ZeroKey));
    }

    // Case 5's reason. A key fell, corridors are on offer, and RU turns every
    // one of them down: opening nothing is a **choice**, not a shortage.
    #[test]
    fn ru_declining_every_corridor_is_named_as_such_not_as_a_missing_key() {
        // C0 changes to Sanctum of Unity II and already has exactly two
        // connected neighbours, so any third corridor turns 2-of-2 into 2-of-3.
        let state = board(
            &[(C0, "toxic_grove", 1), (C1, "gem", 2), (D0, "junk", 1)],
            &[(C0, C1), (C0, D0)],
        );
        let sanctum = choice(OfferKind::Change, "upgrade", 2);
        let verdict = verdict_with(&state, C0, Some(&sanctum), &[], 1, &rush(), None);
        assert!(
            verdict.reasons.contains(&Reason::RuDeclined { slot: C0 }),
            "RU declined the key: {:?}",
            verdict.reasons
        );
        assert!(!verdict.reasons.contains(&Reason::ZeroKey));

        // The same board with a junk kill has nothing to protect, so opening
        // nothing carries no reason of its own — RD is what ranks it last.
        let junk = choice(OfferKind::Change, "museum_of_artefacts", 2);
        let unprotected = verdict_with(&state, C0, Some(&junk), &[], 1, &rush(), None);
        assert!(
            !unprotected
                .reasons
                .iter()
                .any(|r| matches!(r, Reason::RuDeclined { .. } | Reason::ZeroKey)),
            "{:?}",
            unprotected.reasons
        );
    }

    // ---------------------------------------------- the architect rules ---

    // R4's carve-out declines the upgrade that would take the Sanctum's only
    // live target out of the pool: under Consolidation option 1 a tier-1
    // room's upgrade builds tier 3 and its change tier 1. PROPOSED — see
    // [`R4_POOL_CARVE_OUT`].
    #[test]
    fn the_carve_out_ranks_change_above_upgrade_beside_a_live_sanctum() {
        let state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 2), (C2, "corruption", 1)],
            &[(C1, D1), (D1, E1)],
        );
        let profile = with_carve_out();
        let change = verdict_with(
            &state,
            D1,
            Some(&choice(OfferKind::Change, "museum_of_artefacts", 1)),
            &[],
            1,
            &profile,
            Some(Tier::T3),
        );
        let upgrade = verdict_with(
            &state,
            D1,
            Some(&choice(OfferKind::Upgrade, "factory", 3)),
            &[],
            1,
            &profile,
            Some(Tier::T3),
        );
        assert!(
            change.architect > upgrade.architect,
            "change {:?} should outrank upgrade {:?}",
            change.architect,
            upgrade.architect
        );
        assert!(change
            .reasons
            .iter()
            .any(|r| matches!(r, Reason::R4PoolCarveOut { upgrader: C1 })));
        assert!(
            upgrade.architect.vetoed(),
            "the carve-out is a veto, not a tie-break: {:?}",
            upgrade.architect
        );
        assert!(
            upgrade
                .reasons
                .iter()
                .any(|r| matches!(r, Reason::R4CarveOutVeto { upgrader: C1 })),
            "a demoted kill must say why: {:?}",
            upgrade.reasons
        );
    }

    // The carve-out is a profile field because §6e leaves R4-vs-staying-in-the-
    // pool explicitly unresolved. With it off, R4 speaks and the veto is gone.
    #[test]
    fn turning_the_carve_out_off_hands_the_slot_back_to_r4() {
        let state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 2), (C2, "corruption", 1)],
            &[(C1, D1), (D1, E1)],
        );
        let mut profile = rush();
        profile.r4_keep_upgrade_targets = false;
        let upgrade = verdict_with(
            &state,
            D1,
            Some(&choice(OfferKind::Upgrade, "factory", 3)),
            &[],
            1,
            &profile,
            Some(Tier::T3),
        );
        let change = verdict_with(
            &state,
            D1,
            Some(&choice(OfferKind::Change, "museum_of_artefacts", 1)),
            &[],
            1,
            &profile,
            Some(Tier::T3),
        );
        assert!(!upgrade.architect.vetoed());
        assert!(upgrade.reasons.iter().any(|r| matches!(r, Reason::R4)));
        assert!(
            !change
                .reasons
                .iter()
                .any(|r| matches!(r, Reason::R4PoolCarveOut { .. })),
            "the carve-out must be silent on both sides when it is off: {:?}",
            change.reasons
        );
        // RC is silent under option 1; this test checks that disabling the
        // carve-out removes the veto and preserves R4's pool preference.
    }

    // A kill that builds a target line is never vetoed — an upgrade toward
    // the Cradle outranks any drop-pool argument.
    #[test]
    fn the_carve_out_never_vetoes_a_kill_that_builds_a_target_line() {
        let state = board(
            &[(D1, CRADLE_LINE_KEY, 1), (C1, "upgrade", 2)],
            &[(C1, D1), (D1, E1)],
        );
        let upgrade = verdict(
            &state,
            D1,
            Some(&choice(OfferKind::Upgrade, CRADLE_LINE_KEY, 2)),
            &[],
        );
        assert!(!upgrade.architect.vetoed(), "{:?}", upgrade.reasons);
    }

    // A shrine whose pick is already a lottery is not a synergy worth spending
    // a drop-pool slot on, so the carve-out stands down and R4 takes over.
    #[test]
    fn the_carve_out_ignores_a_shrine_whose_picks_are_already_diluted() {
        // C1 is a Shrine of Empowerment: one pick, two connected neighbours.
        let state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 1), (C0, "junk", 1), (C2, "corruption", 1)],
            &[(C0, C1), (C1, D1), (D1, E1)],
        );
        let upgrade = verdict(
            &state,
            D1,
            Some(&choice(OfferKind::Upgrade, "factory", 3)),
            &[],
        );
        assert!(!upgrade.architect.vetoed(), "{:?}", upgrade.reasons);
        assert!(upgrade.reasons.iter().any(|r| matches!(r, Reason::R4)));
    }

    // A Temple Nexus lifts every adjacent room, so no single neighbour is a
    // scarce pick it could lose: the carve-out stands down and R4 speaks. The
    // corridor C1-D1 is open and C1 has only D1 to pick from, so the tier is
    // the only thing that differs from the Sanctum shape the carve-out vetoes.
    #[test]
    fn a_temple_nexus_never_vetoes_maxing_its_neighbour() {
        let state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 3), (C2, "corruption", 1)],
            &[(C1, D1), (D1, E1)],
        );
        let upgrade = verdict_with(
            &state,
            D1,
            Some(&choice(OfferKind::Upgrade, "factory", 3)),
            &[],
            1,
            &with_carve_out(),
            Some(Tier::T3),
        );
        assert!(!upgrade.architect.vetoed(), "{:?}", upgrade.reasons);
        assert!(
            upgrade.reasons.iter().any(|r| matches!(r, Reason::R4)),
            "with no live target to protect, R4 maxes the junk room: {:?}",
            upgrade.reasons
        );
    }

    // Without a shrine that can still hit the slot, R4 takes over and points
    // the other way: max the junk room out of the pool. Option 1's landing
    // from tier 1: the upgrade builds tier 3, the change tier 1.
    #[test]
    fn r4_ranks_upgrade_above_change_when_no_shrine_can_still_hit_the_slot() {
        let state = board(&[(D1, "factory", 1), (C2, "corruption", 1)], &[(D1, E1)]);
        let change = verdict_with(&state, D1, Some(&choice(OfferKind::Change, "museum_of_artefacts", 1)), &[], 1, &rush(), Some(Tier::T3));
        let upgrade = verdict(&state, D1, Some(&choice(OfferKind::Upgrade, "factory", 3)), &[]);
        assert!(
            upgrade.architect > change.architect,
            "only the upgrade builds the tier 3 that empties the slot"
        );
        assert!(upgrade.reasons.iter().any(|r| matches!(r, Reason::R4)));
    }

    fn pool_reasons_at(remaining: u8, carve_out: bool) -> Vec<Reason> {
        let mut state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 2), (C2, "corruption", 1)],
            &[(C1, D1), (D1, E1)],
        );
        state.remaining = remaining;
        let mut profile = rush();
        profile.r4_keep_upgrade_targets = carve_out;
        [OfferKind::Upgrade, OfferKind::Change].into_iter().flat_map(|kind| {
            let line = if kind == OfferKind::Upgrade { "factory" } else { "museum_of_artefacts" };
            // Option 1's landing from tier 1: the upgrade builds 3, the change 1.
            let built = if kind == OfferKind::Upgrade { 3 } else { 1 };
            let verdict = verdict_with(&state, D1, Some(&choice(kind, line, built)), &[], 1, &profile, Some(Tier::T3));
            assert!(!verdict.architect.vetoed(), "no future draw can justify a pool veto");
            if remaining <= 1 {
                assert_eq!(verdict.architect.0[4], 0, "no future draw can justify a pool preference");
            }
            verdict.reasons
        }).filter(|reason| matches!(reason,
            Reason::R4 | Reason::R4PoolCarveOut { .. } | Reason::R4CarveOutVeto { .. }
        )).collect()
    }

    #[test]
    fn r4_is_silent_on_the_last_incursion() {
        assert_eq!(pool_reasons_at(1, false), Vec::<Reason>::new());
    }

    #[test]
    fn r4_is_silent_when_the_budget_is_unknown() {
        assert_eq!(pool_reasons_at(0, false), Vec::<Reason>::new());
    }

    #[test]
    fn r4_still_applies_with_one_future_incursion() {
        assert_eq!(pool_reasons_at(2, false), vec![Reason::R4]);
    }

    #[test]
    fn one_future_incursion_keeps_the_pool_carve_out() {
        let mut state = board(
            &[(D1, "factory", 1), (C1, "upgrade", 2), (C2, "corruption", 1)],
            &[(C1, D1), (D1, E1)],
        );
        state.remaining = 2;
        let profile = with_carve_out();
        let upgrade = verdict_with(
            &state, D1, Some(&choice(OfferKind::Upgrade, "factory", 3)),
            &[], 1, &profile,
            Some(Tier::T3),
        );
        let change = verdict_with(
            &state, D1, Some(&choice(OfferKind::Change, "museum_of_artefacts", 1)),
            &[], 1, &profile,
            Some(Tier::T3),
        );
        assert!(upgrade.architect.vetoed());
        assert!(upgrade.reasons.contains(&Reason::R4CarveOutVeto { upgrader: C1 }));
        assert!(change.reasons.contains(&Reason::R4PoolCarveOut { upgrader: C1 }));
    }

    #[test]
    fn the_pool_carve_out_is_silent_on_the_last_incursion() {
        assert_eq!(pool_reasons_at(1, true), Vec::<Reason>::new());
    }

    #[test]
    fn the_pool_carve_out_is_silent_when_the_budget_is_unknown() {
        assert_eq!(pool_reasons_at(0, true), Vec::<Reason>::new());
    }

    #[test]
    fn the_grade_limit_preserves_the_reroll_preference() {
        let state = board(&[(D1, "museum_of_artefacts", 1)], &[(D1, E1)]);
        let change = choice(OfferKind::Change, "toxic_grove", 2);
        let upgrade = choice(OfferKind::Upgrade, "museum_of_artefacts", 2);
        let mut profile = rush();
        profile.reroll_until_favourable = true;
        let mut verdict = verdict_with(&state, D1, Some(&change), &[], 1, &profile, Some(Tier::T2));
        limit_r4_by_grade(&mut verdict, &[Some(change), Some(upgrade)]);
        assert_eq!(verdict.architect.0[4], 1);
        assert!(verdict.reasons.contains(&Reason::RerollUntilFavourable));
    }

    // R4 never applies to a target line — you do not want the Cradle-line room
    // out of the pool for the sake of a smaller pool.
    #[test]
    fn r4_is_silent_on_a_kill_that_builds_a_target_line() {
        let state = board(&[(D1, CRADLE_LINE_KEY, 1)], &[(D1, E1)]);
        let verdict = verdict(&state, D1, Some(&choice(OfferKind::Upgrade, CRADLE_LINE_KEY, 2)), &[]);
        assert!(!verdict.reasons.iter().any(|r| matches!(r, Reason::R4)));
        assert!(verdict
            .reasons
            .iter()
            .any(|r| matches!(r, Reason::AdvancesTarget { .. })));
    }

    // RC needs the shrine to be *connected* at tiers 1–2; adjacency alone is
    // only enough for the Temple Nexus.
    #[test]
    fn rc_needs_an_open_corridor_to_a_shrine_but_not_to_a_nexus() {
        let unconnected = board(&[(D1, "toxic_grove", 1), (C1, "upgrade", 1)], &[(D1, E1)]);
        let change = choice(OfferKind::Change, "museum_of_artefacts", 2);
        assert!(!verdict_with(&unconnected, D1, Some(&change), &[], 1, &rush(), Some(Tier::T2))
            .reasons
            .iter()
            .any(|r| matches!(r, Reason::Rc { .. })));

        let nexus = board(&[(D1, "toxic_grove", 1), (C1, "upgrade", 3)], &[(D1, E1)]);
        assert!(verdict_with(&nexus, D1, Some(&change), &[], 1, &rush(), Some(Tier::T2))
            .reasons
            .iter()
            .any(|r| matches!(r, Reason::Rc { upgrader: C1 })));
    }

    // ------------------------------------------------------ the margin ----

    // The band must never collapse to zero, or the chain stops breaking genuine
    // coin flips at high rollout counts.
    #[test]
    fn the_noise_margin_never_falls_below_its_floor() {
        assert_eq!(noise_margin(&rush(), 0.0), NOISE_FLOOR);
        assert!(noise_margin(&rush(), 1.0) > NOISE_FLOOR);
        assert!(noise_margin(&rush(), 0.15) > noise_margin(&rush(), 0.05));
    }

    // POE-257: the floor is a magnitude, so it has to move with the units the
    // profile scores in. A profile whose rooms are priced in chaos separates
    // its options by hundreds, and a 0.05 floor there is no band at all — the
    // chain would stop deciding coin flips the moment the valuation switched
    // denominations.
    #[test]
    fn the_floor_is_the_same_fraction_of_a_chaos_denominated_profiles_scale() {
        let mut chaos = rush();
        // Locus at its 2026-09-06 sale delta rather than at 9 on the 1-10
        // ranking: the same room, the same strategy, a hundredfold scale.
        chaos.room_values.insert(Line::Corruption, [0.0, 0.0, 900.0]);

        assert_eq!(noise_margin(&chaos, 0.0), NOISE_FLOOR * 100.0);
        assert_eq!(
            noise_margin(&rush(), 0.0),
            NOISE_FLOOR,
            "and the reference profile is untouched",
        );
    }

    // POE-257: only the FLOOR is a stated magnitude. A standard error is
    // measured in the units of the scores it was computed from, so it already
    // moves with them — scaling it too would widen the band by the square of
    // the denomination and hand every close board to noise.
    #[test]
    fn the_sigma_term_is_the_same_band_whatever_the_profile_is_denominated_in() {
        let mut chaos = rush();
        chaos.room_values.insert(Line::Corruption, [0.0, 0.0, 900.0]);
        // Large enough that the sigma term is what the max picks, on BOTH
        // profiles: 30 beats the reference floor of 0.05 and the chaos floor
        // of 5.0.
        let stderr = 10.0;

        assert_eq!(noise_margin(&chaos, stderr), NOISE_SIGMAS * stderr);
        assert_eq!(
            noise_margin(&chaos, stderr),
            noise_margin(&rush(), stderr),
            "a standard error carries its own units",
        );
    }

    // A table the player zeroed outright has no scale to take a fraction of.
    // Answering 0 would set the band to the sampling error alone and hand
    // every genuine coin flip to noise.
    #[test]
    fn a_profile_worth_nothing_keeps_the_reference_floor() {
        let mut nothing = rush();
        for values in nothing.room_values.values_mut() {
            *values = [0.0, 0.0, 0.0];
        }

        assert_eq!(noise_margin(&nothing, 0.0), NOISE_FLOOR);
    }
}
