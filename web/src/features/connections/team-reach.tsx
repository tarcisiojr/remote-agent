/** O que uma conta de time dá a quem é dele, dito antes de salvar. */
export function TeamReach({ people }: { people: number }) {
  return (
    <p className="max-w-[65ch] text-sm">
      {people === 1 ? "A pessoa deste time" : `As ${people} pessoas deste time`}, e quem entrar depois, poderão ler e
      publicar nos repositórios da lista, mesmo sem acesso a eles com a conta delas.
    </p>
  )
}
