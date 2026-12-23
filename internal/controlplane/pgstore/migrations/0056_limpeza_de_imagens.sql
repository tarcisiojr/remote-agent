-- As imagens construídas que nada usa mais, e desde quando: a limpeza só apaga a que
-- está aqui há dias seguidos. O conteúdo faz parte: outro com o mesmo nome recomeça.
CREATE TABLE image_leftovers (
    ref        text PRIMARY KEY,
    digest     text NOT NULL,
    bytes      bigint NOT NULL DEFAULT 0,
    -- Uma parte que nenhuma outra imagem tem: depois da coleta de lixo do registry,
    -- precisa ter sumido.
    layer      text NOT NULL DEFAULT '',
    first_seen timestamptz NOT NULL,
    last_seen  timestamptz NOT NULL
);

-- Uma linha só. A limpeza nasce desligada.
CREATE TABLE image_cleanup (
    one           boolean PRIMARY KEY DEFAULT true CHECK (one),
    mode          text NOT NULL DEFAULT 'off' CHECK (mode IN ('off', 'report', 'delete')),
    last_run_at   timestamptz,
    last_error    text NOT NULL DEFAULT '',
    -- A recuperação do disco: a hora do dia em que pode acontecer, o pedido de alguém e
    -- desde quando o registry está parado por nós, para religá-lo se cairmos no meio.
    compact_hour  smallint CHECK (compact_hour BETWEEN 0 AND 23),
    time_zone     text NOT NULL DEFAULT '',
    compact_at    timestamptz,
    stopped_at    timestamptz,
    compacted_at  timestamptz,
    compact_error text NOT NULL DEFAULT '',
    compact_doubt text NOT NULL DEFAULT '',
    compact_tries integer NOT NULL DEFAULT 0,
    -- O que já foi apagado e ainda ocupa o disco.
    pending       boolean NOT NULL DEFAULT false,
    pending_bytes bigint NOT NULL DEFAULT 0,
    probe         text NOT NULL DEFAULT ''
);
INSERT INTO image_cleanup DEFAULT VALUES;
