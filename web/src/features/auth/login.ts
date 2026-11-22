import { ApiError, post } from '@/api/client'
import { sessionSchema } from '@/api/schemas'
import { signIn } from './session'

/** Mensagem para a tela; nunca revela se o e-mail existe. */
export function loginErrorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 401) return 'E-mail ou senha incorretos.'
    if (e.status === 429) return 'Tentativas demais. Aguarde alguns minutos e tente de novo.'
    if (e.status === 422) return 'Preencha e-mail e senha.'
  }
  return 'Não foi possível entrar agora. Tente de novo.'
}

export async function login(email: string, password: string): Promise<void> {
  const s = await post('/v1/auth/login', { email: email.trim(), password }, sessionSchema)
  if (!signIn(s.token)) throw new Error('A API devolveu um token ilegível.')
}
