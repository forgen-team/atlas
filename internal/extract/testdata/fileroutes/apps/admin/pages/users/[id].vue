<template><UserCard :id="id" /></template>
<script setup lang="ts">
const route = useRoute()
const id = route.params.id
const { data } = await useFetch(`/api/users/${id}`)
</script>
