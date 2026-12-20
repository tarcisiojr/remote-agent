-- Tempos e limites que o administrador muda na interface. Uma linha só; sem
-- ela, valem os padrões da instalação.
CREATE TABLE platform_limits (
    id         boolean PRIMARY KEY DEFAULT true CHECK (id),
    limits     jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
