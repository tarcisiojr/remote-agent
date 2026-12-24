"""O que muda no banco restaurado, antes de ele valer.

O banco volta no tempo, e os containers e volumes das sandboxes, não. O control
plane age sobre eles pelo que está no banco: com o estado antigo, apagaria ou
entregaria a outra tarefa um workspace que mudou depois da cópia.

Cada ajuste é (tabela, coluna, SQL) e só roda se a coluna existir: o pacote pode
ser de uma versão anterior a ela.
"""

SEMPRE = [
    # Um pacote de antes da escolha das variáveis das tarefas: a migração 0073 daria todas ao
    # que já existe, como numa atualização. Aqui as colunas nascem fechadas, e ela respeita o
    # que encontra. Vem primeiro: adiante, a reserva deixa de ser reconhecida pelo pool.
    ("triggers", "id", """ALTER TABLE public.triggers ADD COLUMN IF NOT EXISTS own_variables jsonb NOT NULL DEFAULT '{"mode": "none"}'"""),
    ("sandboxes", "id", """IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'public.sandboxes'::regclass AND attname = 'own_variables' AND NOT attisdropped) THEN
      ALTER TABLE public.sandboxes ADD COLUMN own_variables jsonb;
      UPDATE public.sandboxes s SET own_variables = '{"mode": "none"}'
        WHERE to_jsonb(s) ->> 'pool' <> '' OR to_jsonb(s) ->> 'origin_task' <> '';
      IF to_regclass('public.tasks') IS NOT NULL THEN
        UPDATE public.sandboxes SET own_variables = '{"mode": "none"}' WHERE id IN (SELECT sandbox_id FROM public.tasks);
      END IF;
    END IF"""),
    # A que esperava uma vaga pode já ter rodado depois da cópia: fica na fila, na mesma
    # ordem, até uma pessoa confirmar que ela ainda precisa começar. O prazo recomeça.
    ("tasks", "restored", """UPDATE public.tasks t SET restored = true, updated_at = now(), waiting_since = now() + f.lugar * interval '1 microsecond'
        FROM (SELECT id, row_number() OVER (ORDER BY waiting_since, id) AS lugar FROM public.tasks WHERE state = 'waiting') f WHERE f.id = t.id"""),
    # Ao iniciar, o control plane apaga a sandbox da tarefa que ainda abria. Um pacote de
    # antes da confirmação não tem como guardar a que esperava.
    ("tasks", "state", """UPDATE public.tasks SET state = 'failed', updated_at = now(),
        detail = 'a plataforma foi restaurada de um backup antes de o agente começar; acione de novo'
        WHERE state = 'starting' OR state = 'waiting' AND to_jsonb(tasks) ->> 'restored' IS DISTINCT FROM 'true'"""),
    ("tasks", "pending", "UPDATE public.tasks SET pending = '', waiting_since = NULL WHERE state <> 'waiting'"),
    # A sandbox de teste e a de um revisor não têm o trabalho de ninguém, e sem o pool
    # elas apareceriam entre as da pessoa, com permissão de publicar. Vem antes da linha que o esvazia.
    ("sandboxes", "pool", "DELETE FROM public.sandboxes WHERE pool LIKE 'test:%' OR pool LIKE 'review:%'"),
    # A revisão pode ter terminado depois da cópia: retomá-la comentaria de novo. As
    # notas já publicadas ficam, para a próxima revisão as atualizar.
    ("reviews", "state", """UPDATE public.reviews SET state = 'failed', sandbox_id = '', deadline = NULL, updated_at = now(),
        data = (data - '{next,nextBy,change,files,result,retryAt,noBudget,unready}'::text[]) || '{"detail": "a plataforma foi restaurada de um backup antes de a revisão terminar"}'
        WHERE state NOT IN ('done', 'failed')"""),
    # O revisor pode ter sido desligado depois da cópia: quem cuida do gatilho o liga de novo.
    ("triggers", "review", "UPDATE public.triggers SET review = NULL"),
    # E o agente que publica prints sozinho: numa imagem pode haver um segredo.
    ("triggers", "prints", "UPDATE public.triggers SET prints = NULL"),
    # Pela mesma razão, a correção do CI. O que ela acompanhava pode já ter tido outras
    # tentativas ou sido mesclado: não recomeça, e a contagem fica como estava.
    ("triggers", "fix", "UPDATE public.triggers SET fix = NULL"),
    ("change_fixes", "check_at", """UPDATE public.change_fixes SET state = 'stopped', check_at = NULL, updated_at = now(),
        data = (data - 'undo') || '{"detail": "a plataforma foi restaurada de um backup; comente no MR ou PR para o agente continuar"}'
        WHERE state NOT IN ('done', 'stopped') OR check_at IS NOT NULL"""),
    # A tarefa dividida pode ter terminado depois da cópia, e as partes trabalhariam de novo:
    # fica parada até a pessoa confirmar, e sem as variáveis dela, como as outras tarefas.
    ("splits", "held", """UPDATE public.splits SET held = state IN ('running', 'joining'), open = state IN ('running', 'joining'),
        version = version + 1, updated_at = now(), data = data || '{"variables": {"mode": "none"}}'"""),
    # A reserva pode já ter dono: seria entregue a outra tarefa, ou apagada.
    ("sandboxes", "pool", "UPDATE public.sandboxes SET pool = '' WHERE pool <> ''"),
    # Sem a referência, retomar criaria a sandbox de novo e copiaria o blueprint
    # por cima do workspace. O nome é o mesmo no Docker e no Kubernetes.
    ("sandboxes", "provider_ref", "UPDATE public.sandboxes SET provider_ref = 'ra-' || id WHERE provider_ref = ''"),
    # Em suspending, o control plane olha ao iniciar se ela está mesmo ligada e
    # anota o que viu. Em deleting, ele a apagaria. A data nova recomeça o prazo
    # para apagar a sandbox de uma tarefa concluída.
    ("sandboxes", "state", """UPDATE public.sandboxes SET updated_at = now(),
        state = CASE state WHEN 'failed' THEN state ELSE 'suspending' END"""),
    # O aviso de exclusão, a data e o "tudo enviado" são de antes da cópia, e a
    # pessoa pode ter trabalhado nela depois. O dono é avisado de novo.
    ("sandboxes", "delete_at", """UPDATE public.sandboxes SET suspended_at = now(), delete_at = NULL, notice_at = NULL,
        notice_sent = false, keep_on_until = NULL, keep_on_since = NULL, work = 'unknown', agreed_keep = 0"""),
    # São só cópias para clonar mais rápido, e as trocadas depois não existem mais.
    ("repo_bases", "volume", "DELETE FROM public.repo_bases"),
    # Cada renovação do acesso de uma conta autorizada no servidor de código vale uma
    # vez, e a da cópia já foi gasta. Usá-la de novo ainda poderia derrubar o acesso da
    # plataforma de onde a cópia veio. O dono autoriza de novo, e a conta é a mesma.
    # A de um App instalado não gasta nada, mas a cópia teria a chave dele e agiria nos
    # mesmos repositórios que a plataforma de origem: quem cuida do time confirma antes.
    ("git_connections", "reconnect", "UPDATE public.git_connections SET reconnect = 'restored' WHERE auth <> 'token'"),
    # A cópia traria de volta um token de API revogado depois dela, talvez porque
    # vazou, e nada no banco diria isso. Quem ainda usa um cria outro.
    ("api_tokens", "token_hash", "DELETE FROM public.api_tokens"),
    # E um login no navegador que a pessoa ou quem administra encerrou depois. Todos entram de novo.
    ("web_sessions", "token_hash", "DELETE FROM public.web_sessions"),
    # E um login à espera do código. O segundo fator volta, como a senha: sem ele, restaurar o
    # contornaria. Já um código de recuperação usado depois da cópia valeria de novo: a pessoa
    # entra com o aplicativo e gera outros.
    ("login_steps", "token_hash", "DELETE FROM public.login_steps"),
    ("recovery_codes", "code_hash", "DELETE FROM public.recovery_codes"),
    ("second_factors", "confirmed_at", "DELETE FROM public.second_factors WHERE confirmed_at IS NULL"),
    # E o time que um grupo do SCIM deu: a pessoa pode ter saído dele depois, e o provedor não
    # avisa de novo do que já avisou. Quem estava por ele sai, com o que era dela, e volta quando
    # alguém ligar os grupos que ele reenviar. Vem antes de a fonte dos grupos ser esquecida.
    ("login_groups", "source", """UPDATE public.blueprints b SET team_id = NULL FROM public.team_members m JOIN public.login_groups g ON g.provider = m.from_group AND g.source = 'scim'
          WHERE b.team_id = m.team_id AND b.created_by = m.user_id::text AND b.account_team <> b.team_id;
        DELETE FROM public.team_members WHERE from_group IN (SELECT provider FROM public.login_groups WHERE source = 'scim');
        UPDATE public.login_groups SET source = 'login', admin_directory_group = '';
        UPDATE public.login_group_links SET directory_group = ''"""),
    ("directory_groups", "name", "DELETE FROM public.directory_groups"),
    # Pela mesma razão, o papel de administrador que um deles deu, se sobra outro que consegue entrar:
    # com o login por senha desligado, uma conta própria não entra. É a regra de lockAdmins.
    ("users", "admin_group", """UPDATE public.users SET role = 'dev', external_role = false, admin_group = '' WHERE admin_group <> '' AND role = 'admin'
        AND EXISTS (SELECT 1 FROM public.users WHERE role = 'admin' AND admin_group = '' AND NOT disabled
          AND (NOT starts_with(subject, 'local|') OR (SELECT local_enabled FROM public.login_settings)))"""),
    # E a ligação de um grupo do provedor de login a um time, ou ao papel de administrador, que
    # pode ter sido desfeita depois. Ficam para conferir, e nada vale até alguém dar o nome do campo.
    ("login_groups", "claim", "UPDATE public.login_groups SET claim = '', admin_group = '', problem = '', problem_at = NULL, notified_at = NULL"),
    # E o token com que o provedor de login manda pessoas (SCIM), que pode ter sido revogado.
    ("directory_tokens", "token_hash", "DELETE FROM public.directory_tokens"),
    # E quem ele desligou depois da cópia, que voltaria a entrar. Todas as que ele mandou ficam
    # bloqueadas até ele as mandar de novo ou elas entrarem por ele, o que prova que ainda podem.
    # A que quem administra bloqueou depois volta como as outras contas: o guia manda conferir.
    ("directory_users", "restored", """WITH mandadas AS (UPDATE public.directory_users SET active = false, restored = true
          WHERE active AND deleted_at IS NULL AND provider IN (SELECT provider FROM public.directories WHERE enabled) RETURNING account_id)
        UPDATE public.users SET blocked_by_provider = true, disabled = true WHERE id IN (SELECT account_id FROM mandadas)"""),
    # Os avisos de antes da cópia não seguram os de agora.
    ("directory_notices", "key", "DELETE FROM public.directory_notices"),
    ("directories", "problem", """UPDATE public.directories SET problem = 'a plataforma foi restaurada de um backup; crie outro token e faça o provedor mandar todas as pessoas de novo',
        problem_at = now() WHERE enabled"""),
    # Pela mesma razão, um convite para acompanhar uma sessão, que pode ter sido
    # revogado. E a sessão de agora pode não ser a que o dono compartilhou.
    ("session_shares", "session", "DELETE FROM public.session_shares"),
    # E o controle de uma sessão. A linha fica: ela diz que os commits da sandbox podem
    # ser de quem a conduziu.
    ("session_drives", "ended_at", """UPDATE public.session_drives SET ended_at = now(), reason = 'restaurada de um backup'
        WHERE ended_at IS NULL"""),
    # E uma oferta de trabalho, que pode ter sido aceita, recusada ou cancelada depois.
    ("handoffs", "summary", "DELETE FROM public.handoffs"),
    # E o pedido à espera da primeira sessão, que pode já ter sido feito: o agente o repetiria.
    ("sandbox_prompts", "text", "DELETE FROM public.sandbox_prompts"),
    # E um destino de rede liberado a um blueprint ou a um time, que pode ter sido encerrado; os
    # pedidos já podem ter resposta. As listas e o limite de cada sandbox ficam: só fecham.
    ("network_grants", "host", "DELETE FROM public.network_grants"),
    ("network_requests", "host", "DELETE FROM public.network_requests"),
    # E uma variável de time ou de um repositório, que pode ter sido apagada ou trocada. O valor
    # não está no pacote (cofre.py): quem cuida dela a guarda de novo.
    ("variables", "repo", "DELETE FROM public.variables"),
    # E um servidor MCP, que pode ter sido apagado, desligado ou trocado de credencial. O cadastro
    # fica, desligado e sem os cabeçalhos, que não estão no pacote: quem cuida dele o salva de novo.
    ("mcp_servers", "ready", "UPDATE public.mcp_servers SET ready = false, enabled = false, unattended = false"),
    # E a conexão de uma pessoa a um deles, que pode ter sido desfeita. Os tokens não estão no
    # pacote: ela autoriza de novo.
    ("mcp_logins", "issuer", "DELETE FROM public.mcp_logins"),
    # E um canal de chat, com as contas ligadas a ele: uma pode ter sido desfeita, e duas cópias
    # da plataforma responderiam pelo mesmo app. Os segredos não estão no pacote.
    ("chat_channels", "service", "DELETE FROM public.chat_channels"),
    ("chat_messages", "service", "DELETE FROM public.chat_messages"),
    # O dono pode ter fechado depois as variáveis que as tarefas dele recebem: ninguém as
    # recebe até ele escolher de novo. As sandboxes que ele mesmo abriu ficam como estão.
    ("triggers", "own_variables", """UPDATE public.triggers SET own_variables = '{"mode": "none"}'"""),
    ("sandboxes", "own_variables", """UPDATE public.sandboxes SET own_variables = '{"mode": "none"}' WHERE own_variables IS NOT NULL"""),
    ("sandboxes", "freed_variables", "UPDATE public.sandboxes SET freed_variables = '{}'"),
    # A rede de onde foi restaurado pode ser outra: a plataforma confere de novo.
    ("network_identity", "state", "DELETE FROM public.network_identity"),
    # O banco não sabe das imagens construídas depois da cópia, nem de quem as usa.
    # Alguém liga a limpeza de novo, depois de conferir. stopped_at fica: se o
    # registry estava parado, o control plane o religa.
    ("image_cleanup", "mode", """UPDATE public.image_cleanup SET mode = 'off', last_run_at = NULL, last_error = '',
        compact_at = NULL"""),
    ("image_leftovers", "ref", "DELETE FROM public.image_leftovers"),
    # O banco antigo não sabe quais workspaces de blueprint passaram a valer depois.
    ("workspace_leftovers", "volume", "DELETE FROM public.workspace_leftovers"),
    # E o volume que o blueprint aponta pode já ter sido trocado: quem edita confirma de novo.
    ("blueprint_upkeep", "workspace", "UPDATE public.blueprint_upkeep SET workspace = false"),
    # O resultado da rodada em curso se perdeu com a sandbox dela, e a imagem pode não
    # existir mais: a versão em vigor continua valendo, e quem edita salva de novo.
    ("blueprint_versions", "needs_test", "UPDATE public.blueprint_versions SET status = 'rejected' WHERE status = 'testing'"),
    ("blueprint_runs", "finished_at", "DELETE FROM public.blueprint_runs WHERE finished_at IS NULL"),
    # A data vencida faria todas as atualizações começarem de uma vez.
    ("blueprint_upkeep", "next_run_at", "UPDATE public.blueprint_upkeep SET next_run_at = NULL"),
    # A auditoria que esperava não sai mais: o período fica no webhook, para quem administra
    # completar o destino pelo arquivo. Antes do ajuste da fila, que a descarta.
    ("webhooks", "audit_gap_since", """UPDATE public.webhooks w SET audit_gap_since = least(w.audit_gap_since, d.since),
        audit_gap_until = CASE WHEN w.audit_gap_since IS NOT NULL AND w.audit_gap_until IS NULL THEN NULL ELSE now() END
        FROM (SELECT webhook_id, min(created_at) AS since FROM public.webhook_deliveries
              WHERE type = 'audit.recorded' AND NOT manual AND status = 'pending' GROUP BY webhook_id) d WHERE d.webhook_id = w.id"""),
    # O apagado só esperava a fila dele acabar.
    ("webhooks", "removed", "DELETE FROM public.webhooks WHERE removed"),
    # O que esperava na fila já saiu depois da cópia, ou conta o que não vale mais.
    ("webhook_deliveries", "status", """UPDATE public.webhook_deliveries SET status = 'discarded', lease_until = NULL,
        body = CASE WHEN last_attempt_at IS NULL THEN '' ELSE body END WHERE status = 'pending'"""),
    # Um prazo da época da cópia, que alguém pode ter aumentado depois, apagaria
    # registros minutos após a restauração. Tudo fica até alguém os definir de novo.
    ("data_retention", "revision", "UPDATE public.data_retention SET audit_days = 0, task_days = 0, usage_days = 0, revision = revision + 1"),
]

SEM_AUTOMACAO = [
    # Quem espera trabalharia no repositório de verdade, a partir de uma cópia para testes.
    ("tasks", "restored", """UPDATE public.tasks SET state = 'failed', restored = false, pending = '', waiting_since = NULL,
        detail = 'esta plataforma foi restaurada sem automação' WHERE state = 'waiting'"""),
    ("splits", "held", """UPDATE public.splits SET state = 'canceled', held = false, open = false, version = version + 1, updated_at = now(),
        data = jsonb_set(data, '{parts}', (SELECT coalesce(jsonb_agg(CASE WHEN p ->> 'state' IN ('waiting', 'starting', 'running') THEN p || '{"state": "canceled"}' ELSE p END ORDER BY n), '[]')
          FROM jsonb_array_elements(data -> 'parts') WITH ORDINALITY AS t(p, n)))
          || CASE WHEN data -> 'join' ->> 'state' IN ('waiting', 'starting', 'running') THEN jsonb_build_object('join', data -> 'join' || '{"state": "canceled"}') ELSE '{}' END
        WHERE state NOT IN ('done', 'canceled')"""),
    ("triggers", "warm", "UPDATE public.triggers SET warm = 0"),
    ("triggers", "next_run_at", "UPDATE public.triggers SET next_run_at = NULL"),
    # O endereço e o segredo do webhook vêm do id: com outro, o antigo é recusado.
    # As duas tabelas mudam no mesmo comando por causa da chave estrangeira.
    ("triggers", "secret_hash", """FOR velho IN SELECT id FROM public.triggers t WHERE to_jsonb(t)->>'provider' IS DISTINCT FROM 'schedule' LOOP
        novo := 'trg-' || replace(gen_random_uuid()::text, '-', '');
        WITH trocado AS (UPDATE public.triggers SET id = novo, secret_hash = '' WHERE id = velho)
        UPDATE public.tasks SET trigger_id = novo WHERE trigger_id = velho;
      END LOOP"""),
    # As atualizações usariam as contas de código das pessoas.
    ("blueprint_upkeep", "refresh", "UPDATE public.blueprint_upkeep SET refresh = false, on_fix = false, next_run_at = NULL"),
    # A cópia para testes avisaria os programas de verdade do que só acontece nela.
    ("webhooks", "audit_gap_since", """UPDATE public.webhooks SET audit_gap_since = CASE WHEN audit_gap_until > now() - interval '7 days' THEN audit_gap_since ELSE now() END, audit_gap_until = NULL
        WHERE state = 'active' AND scope = 'organization' AND 'audit.recorded' = ANY (events) AND (audit_gap_since IS NULL OR audit_gap_until IS NOT NULL)
        AND EXISTS (SELECT 1 FROM public.webhook_policy WHERE enabled)"""),
    ("webhook_policy", "enabled", "UPDATE public.webhook_policy SET enabled = false"),
    ("triggers", "last_event", "UPDATE public.triggers SET last_event = 'desligado ao restaurar um backup', last_event_at = now()"),
]


def sql(sem_automacao=False):
    partes = "\n".join(f"""  IF EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = to_regclass('public.{tabela}') AND attname = '{coluna}' AND NOT attisdropped) THEN
    {comando};
  END IF;""" for tabela, coluna, comando in SEMPRE + (SEM_AUTOMACAO if sem_automacao else []))
    return f"DO $$ DECLARE velho text; novo text; BEGIN\n{partes}\nEND $$;"
