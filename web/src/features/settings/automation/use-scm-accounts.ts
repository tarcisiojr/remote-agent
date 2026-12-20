import { useQuery } from "@tanstack/react-query"

import { api } from "@/lib/api"
import { type ScmProvider } from "@/lib/scm"
import { queryKeys } from "@/lib/query-keys"

/** Contas conectadas; undefined enquanto não se sabe. */
export function useScmAccounts(): Record<ScmProvider, boolean | undefined> & {
  githubURL?: string
} {
  const gitlab = useQuery({
    queryKey: queryKeys.scmAccount("gitlab"),
    queryFn: () => api.getGitLab(),
  })
  const github = useQuery({
    queryKey: queryKeys.scmAccount("github"),
    queryFn: () => api.getGitHub(),
  })
  return {
    gitlab: gitlab.data?.configured,
    github: github.data?.configured,
    githubURL: github.data?.baseUrl,
  }
}
