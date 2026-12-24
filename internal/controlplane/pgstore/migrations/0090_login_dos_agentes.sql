-- De que conta é o login de cada agente de uma pessoa (ADR 0067). Só o id da conta: token e
-- senha nunca passam por aqui. Quem já usava a plataforma começa sem linha nenhuma, e a
-- primeira conta que se vê é aceita sem perguntar.
CREATE TABLE agent_logins (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    agent   text NOT NULL,
    -- version impede que duas mudanças se percam.
    version integer NOT NULL,
    data    jsonb NOT NULL,
    PRIMARY KEY (user_id, agent)
);
