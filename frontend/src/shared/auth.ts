import { defineStore } from 'pinia'
import { api, clearSession, getStoredUser, getToken, setStoredUser, setToken } from './api'
import type { LoginResult, User } from './types'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    token: getToken(),
    user: getStoredUser() as User | null,
  }),
  getters: {
    isLoggedIn: (state) => !!state.token,
    isAdmin: (state) => state.user?.role === 'admin',
  },
  actions: {
    setSession(token: string, user: User | { id: number; username: string; role: string }) {
      this.token = token
      this.user = user as User
      setToken(token)
      setStoredUser(user as User)
    },
    async login(username: string, password: string) {
      const data = await api.post<LoginResult>('/api/v1/auth/login', { username, password })
      this.setSession(data.access_token, data.user)
      return data.user
    },
    async register(payload: { username: string; password: string; email?: string; invite_code?: string }) {
      const data = await api.post<LoginResult>('/api/v1/auth/register', payload)
      this.setSession(data.access_token, data.user)
      return data.user
    },
    async refreshMe() {
      const user = await api.get<User>('/api/v1/auth/me')
      this.user = user
      setStoredUser(user)
      return user
    },
    updateToken(token: string) {
      this.token = token
      setToken(token)
    },
    logout() {
      this.token = ''
      this.user = null
      clearSession()
    },
  },
})
