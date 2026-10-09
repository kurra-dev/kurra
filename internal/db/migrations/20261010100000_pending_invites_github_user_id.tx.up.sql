SET statement_timeout = 0;

-- GitHub's numeric user id of the invited login, resolved when the invite is
-- made. A login can change hands (a rename frees it, a deleted account's name
-- can be taken); the id cannot, so an invite is accepted by the account that
-- had the login when it was invited and by no later holder of the name. Invites
-- made before this column carry none and match no one: re-invite.
ALTER TABLE pending_invites ADD COLUMN github_user_id text NOT NULL DEFAULT '';
