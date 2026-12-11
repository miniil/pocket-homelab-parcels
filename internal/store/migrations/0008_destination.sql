ALTER TABLE parcels
    ADD COLUMN destination_postal_code TEXT NOT NULL DEFAULT '';

ALTER TABLE parcels
    ADD COLUMN destination_country TEXT NOT NULL DEFAULT '';
