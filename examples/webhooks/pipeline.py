"""Dispara uma pipeline do GitLab quando um agente abre um merge request.

    WEBHOOK_SECRET=whsec_... GITLAB_URL=https://git.example.com PIPELINE_PROJECT=42 \\
    PIPELINE_TOKEN=... PIPELINE_REF=main python3 pipeline.py

PIPELINE_TOKEN é um token de gatilho do projeto (Settings > CI/CD > Pipeline
trigger tokens). A pipeline recebe CHANGE_URL e REPOSITORY como variáveis: são
textos de fora, então use-as sempre entre aspas nos scripts dela.
"""

import os
import urllib.parse
import urllib.request

from receptor import listen


def start_pipeline(event):
    if event["type"] != "change.opened":
        return
    data = event["data"]
    form = urllib.parse.urlencode({
        "token": os.environ["PIPELINE_TOKEN"],
        "ref": os.environ.get("PIPELINE_REF", "main"),
        "variables[CHANGE_URL]": data["change"]["url"],
        "variables[REPOSITORY]": data["sandbox"].get("repository", ""),
    }).encode()
    project = urllib.parse.quote(os.environ["PIPELINE_PROJECT"], safe="")
    url = f"{os.environ['GITLAB_URL']}/api/v4/projects/{project}/trigger/pipeline"
    # Uma recusa levanta um erro, e a plataforma envia o evento de novo. O prazo
    # fica abaixo dos 10 segundos que ela espera.
    with urllib.request.urlopen(url, data=form, timeout=5):
        print("pipeline disparada", event["id"], flush=True)


if __name__ == "__main__":
    listen(start_pipeline)
