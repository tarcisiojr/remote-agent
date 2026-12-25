-- O que o editor no navegador de cada sandbox reserva, para somar ao uso dela (ADR 0068). Zero é
-- sem editor aberto. Eles vivem na memória da plataforma: a partida dela volta tudo a zero.
ALTER TABLE sandboxes
    ADD COLUMN web_editor_cpus      integer NOT NULL DEFAULT 0,
    ADD COLUMN web_editor_memory_mb integer NOT NULL DEFAULT 0;
