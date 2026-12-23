-- O que o dono abre num convite além da tela da sessão. Aditiva: os convites que já
-- existem não ganham nada, e um convite novo começa sem elas.
-- Nulo é fechado. Aberto, guarda o time em que a sandbox estava (vazio, nenhum): se ela
-- mudar de time, a permissão não vai junto.
ALTER TABLE session_shares ADD COLUMN changes_team text;
ALTER TABLE session_shares ADD COLUMN attachments_team text;
