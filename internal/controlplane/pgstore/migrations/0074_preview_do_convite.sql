-- O preview que o dono abre num convite: uma porta só. Aditiva: os convites que já existem
-- não ganham nada, e um convite novo começa sem ele.
-- preview_team segue a regra de changes_team: nulo é fechado, e a permissão não acompanha a
-- sandbox que muda de time.
ALTER TABLE session_shares ADD COLUMN preview_team text;
ALTER TABLE session_shares ADD COLUMN preview_port integer CHECK (preview_port BETWEEN 1 AND 65535);
ALTER TABLE session_shares ADD CONSTRAINT session_shares_preview CHECK ((preview_team IS NULL) = (preview_port IS NULL));
