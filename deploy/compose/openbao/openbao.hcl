# OpenBao do ambiente local: dados em disco e destrancado sozinho ao iniciar.
# Em produção, use TLS, três nós e um seal por KMS/HSM em vez da chave estática.
ui           = false
api_addr     = "http://openbao:8200"
cluster_addr = "http://openbao:8201"

# O padrão é 32 dias: um ambiente parado por mais tempo perderia o acesso ao
# cofre, porque ninguém renovaria o token do control plane.
max_lease_ttl = "87600h"

listener "tcp" {
  address     = "0.0.0.0:8200"
  tls_disable = true
}

storage "raft" {
  path    = "/openbao/file"
  node_id = "local"
}

# A chave vem do .env local, gerado por env.sh. Sem ela, os dados não abrem.
seal "static" {
  current_key_id = "local-1"
  current_key    = "env://OPENBAO_SEAL_KEY"
}

# Roda só na primeira inicialização; o token root é revogado em seguida.
initialize "remote_agents" {
  request "kv" {
    operation = "update"
    path      = "sys/mounts/secret"
    data = {
      type    = "kv"
      options = { version = "2" }
    }
  }

  # O control plane só mexe nos próprios segredos.
  request "policy" {
    operation = "update"
    path      = "sys/policies/acl/controlplane"
    data = {
      policy = <<EOT
path "secret/data/remote-agents/*" { capabilities = ["create", "read", "update", "delete"] }
path "secret/metadata/remote-agents/*" { capabilities = ["read", "delete", "list"] }
EOT
    }
  }

  request "token" {
    operation = "update"
    path      = "auth/token/create"
    data = {
      id = {
        eval_type       = "string"
        eval_source     = "env"
        env_var         = "OPENBAO_TOKEN"
        require_present = true
      }
      policies  = ["controlplane"]
      no_parent = true
      period    = "87600h"
    }
  }
}
