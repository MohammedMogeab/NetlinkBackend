-- 0029 — a code bought for somebody else is not the buyer's own code
--
-- ─── The bug this exists to fix ──────────────────────────────────────────
--
-- store.Cards.ActiveForUser is what the Home screen and the كودي screen read.
-- It picks the customer's active card, or failing that THE MOST RECENT unused
-- one. That rule was written when a customer could only ever hold one usable
-- card, and it is wrong the moment they hold two.
--
-- A customer buys a package for his brother. He picks "give me a separate
-- code" at checkout, pays, sends the code on WhatsApp. He now owns two cards.
-- If his own card is still 'unused' — bought and not yet connected with — the
-- brother's card is the newer of the two, so ActiveForUser returns it. His
-- Home screen shows the brother's code as his own, and his own code is not on
-- any screen in the app.
--
-- ─── Why a column, and not a cleverer ORDER BY ───────────────────────────
--
-- Ordering unused cards oldest-first fixes the case above and nothing else.
-- Buy the gift BEFORE buying your own package and it is wrong again, in the
-- same way, with no error anywhere. Any ordering rule is a guess at which card
-- the customer thinks of as theirs.
--
-- The customer is not guessing. The checkout row he taps says, in his own
-- language, "رمز جديد خاص به، لشخص آخر" — a new code of its own, for someone
-- else. That is an intention stated out loud, and the only reason the server
-- could not act on it was that there was nowhere to put it.
--
-- ─── Why it is on BOTH tables ────────────────────────────────────────────
--
-- The order is created in one request and fulfilled in another — a payment
-- webhook, minutes later, with no app in the loop. So the intention has to
-- survive on the order to still be there when the card is written. cards gets
-- it too because cards is what ActiveForUser reads, and a join to orders on
-- every Home screen load to answer "whose code is this" would be paying
-- forever for a boolean.
--
-- This is the same shape as orders.is_top_up, which is on the order and
-- becomes cards.replaces_card_id on the card.

BEGIN;

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS for_someone_else boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN orders.for_someone_else IS
    'The buyer said at checkout that this purchase is for another person. '
    'Carried onto the card at fulfilment, which happens in a later request. '
    'Mutually exclusive with is_top_up in practice — a top-up adds to the '
    'buyer''s own balance — but not constrained, because the two answer '
    'different questions and a CHECK between them would be asserting that the '
    'checkout screen can only ever offer these two choices.';

ALTER TABLE cards
    ADD COLUMN IF NOT EXISTS for_someone_else boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN cards.for_someone_else IS
    'This code was bought as a gift and is not the owner''s own code. Two '
    'consequences: ActiveForUser never returns it while the owner holds a '
    'card of his own, and Claim lets whoever holds the code take it — the '
    'same rule a supplier''s voucher already has. Cleared when it is claimed, '
    'because it is then the claimer''s own card.';

-- Deliberately no index.
--
-- Every read of this column is already filtered by owner_user_id, and
-- cards_owner_idx from 0003 serves that. A customer holds a handful of cards,
-- so the boolean is a sort key over a tiny result set, not a filter over a
-- large one. An index here would be read by nothing.

-- ─── Nothing is backfilled, and that is a decision ───────────────────────
--
-- Every card in the database today was created before the app could send this
-- flag, so every one of them is already false and that is correct: nobody has
-- ever been able to say a purchase was for somebody else.
--
-- The cards that LOOK like gifts — one staging account holds nine of them —
-- are not. They are the top-up bug: the app never sent the topUp field, so
-- purchases meant for the customer's own balance silently became separate
-- cards. Marking those as gifts would record an intention their owner never
-- had, and would hide his own data from him permanently. They need merging,
-- which is a one-off job and not a migration.

COMMIT;
