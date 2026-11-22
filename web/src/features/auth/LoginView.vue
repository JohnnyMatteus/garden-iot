<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { login, loginErrorMessage } from './login'

const router = useRouter()
const email = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  busy.value = true
  error.value = ''
  try {
    await login(email.value, password.value)
    await router.push({ name: 'home' })
  } catch (e) {
    error.value = loginErrorMessage(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <main class="login">
    <v-card class="pa-6" max-width="420" width="100%">
      <p class="legenda text-medium-emphasis mb-1">Prancheta da horta</p>
      <h1 class="text-h5 mb-4">Entrar na Cota</h1>
      <form @submit.prevent="submit">
        <v-text-field
          v-model="email" label="E-mail" type="email" autocomplete="username" variant="outlined"
          :disabled="busy" @update:model-value="error = ''"
        />
        <v-text-field
          v-model="password" label="Senha" type="password" autocomplete="current-password" variant="outlined"
          :error-messages="error" :disabled="busy" @update:model-value="error = ''"
        />
        <v-btn type="submit" color="primary" block :loading="busy" :disabled="!email.trim() || !password">Entrar</v-btn>
      </form>
      <p class="text-caption text-medium-emphasis mt-4">
        Em desenvolvimento: <code class="cota">dono@demo.garden</code> com a senha de dev do README.
      </p>
    </v-card>
  </main>
</template>

<style scoped>
.login {
  min-height: 100vh;
  display: grid;
  place-items: center;
  padding: 16px;
  background: rgb(var(--v-theme-background));
}
</style>
