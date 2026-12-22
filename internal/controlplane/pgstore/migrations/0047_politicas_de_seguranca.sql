-- Proteger o branch padrão é o padrão das instalações novas. Quem já usa continua
-- publicando como antes, até a organização mudar. Numa instalação nova ainda não
-- há ninguém aqui: a conta do primeiro administrador nasce depois das migrações.
UPDATE organization SET policy = policy || '{"git": {"protectDefault": "off"}}'
WHERE EXISTS (SELECT 1 FROM users);
