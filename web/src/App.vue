<script setup lang="ts">
import { useRoute } from 'vue-router'
import AppShell from './components/AppShell.vue'
import ReconfirmDialog from './components/ReconfirmDialog.vue'
import UpdateToast from './components/UpdateToast.vue'
import ProblemView from './views/ProblemView.vue'
import { problem } from './problem'

const route = useRoute()
</script>

<template>
  <ProblemView
    v-if="problem.error"
    :error="problem.error"
  />
  <RouterView v-else-if="route.meta.public" />
  <AppShell v-else>
    <RouterView />
  </AppShell>
  <ReconfirmDialog />
  <UpdateToast />
</template>
