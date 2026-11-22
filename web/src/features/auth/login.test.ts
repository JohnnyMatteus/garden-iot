import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { loginErrorMessage } from './login'

describe('loginErrorMessage', () => {
  it('não distingue e-mail inexistente de senha errada', () => {
    expect(loginErrorMessage(new ApiError(401, null))).toBe('E-mail ou senha incorretos.')
  })
  it('explica o bloqueio por tentativas', () => {
    expect(loginErrorMessage(new ApiError(429, null))).toContain('Tentativas demais')
  })
  it('cai numa mensagem genérica para falha de rede', () => {
    expect(loginErrorMessage(new Error('fetch failed'))).toContain('Não foi possível')
  })
})
