<script setup lang="ts">
defineProps<{ title: string; button: string; error: string; disabled: boolean }>()
defineEmits<{ submit: [] }>()
</script>

<template>
  <main class="auth">
    <form @submit.prevent="$emit('submit')">
      <img src="/icon.svg" alt="" width="80" height="80" />
      <h1>{{ title }}</h1>
      <slot />
      <p v-if="error" role="alert">{{ error }}</p>
      <button class="btn btn--primary" :disabled="disabled">{{ button }}</button>
    </form>
  </main>
</template>

<style scoped>
.auth {
  min-height: 100dvh;
  display: grid;
  place-items: center;
  padding: var(--sp-4);
}

form {
  display: grid;
  justify-items: center;
  gap: var(--sp-3);
  width: min(100%, 300px);
}

h1 {
  font-weight: 800;
  text-align: center;
  text-wrap: balance;
}

.btn {
  width: 100%;
  min-height: 48px;
}

p {
  color: var(--danger);
  font-size: var(--fs-sm);
  text-align: center;
}
</style>
