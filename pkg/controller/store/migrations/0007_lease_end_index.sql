-- upgradoor controller schema, step 7: the leases are found by their end, for
-- the public maintenance windows: the open ones (no end) and those that ended
-- after a time.

CREATE INDEX leases_ended ON leases(ended_at);
