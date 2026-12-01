ALTER TABLE participants ADD COLUMN private_enc text
    CONSTRAINT participants_private_enc_check CHECK (private_enc IS NULL OR left(private_enc, 3) = 'v1:');
ALTER TABLE drivers ADD COLUMN private_enc text
    CONSTRAINT drivers_private_enc_check CHECK (private_enc IS NULL OR left(private_enc, 3) = 'v1:');
