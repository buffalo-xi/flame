// The single implementation of the handler (response script) config.
//
// Background: Http / Rpc / Mcp / LLM each carried their own copy - five refs, five change handlers that only call
// save, and two blocks of boilerplate for reading and writing the config. The read-back block shared a bug: it only
// wrote `if (cfg.handler) {...}` with no else, so switching from a node that has a script to one that does not left
// the previous node's script on screen.
//
// The names used in the templates (handlerEnabled / handleHandlerToggle ...) are returned as-is, so the panels do not
// have to change their markup.
//
// Covers Http / Rpc / Mcp. LLM is not wired to this: its handler lives in llm.handler, and "enable pre-fills a default
// script when the editor is empty" is deliberate behaviour there, so adopting this module would change its semantics.
import { ref } from 'vue'

// The language dropdown comes from each panel's own handlerLanguages (they differ by one filter, so it is not worth
// pulling in here).
export function useHandlerConfig({
  defaultLang = 'lua',
  onChange = () => {}
} = {}) {
  const handlerEnabled = ref(false)
  const handlerScript = ref('')
  const handlerLang = ref(defaultLang)
  const handlerTimeoutEnabled = ref(false)
  const handlerTimeoutSeconds = ref(30)

  // Read back from config.handler; with no handler, reset to the defaults so the previous node's content cannot linger
  const handlerLoad = (handler) => {
    handlerEnabled.value = !!handler
    handlerScript.value = handler?.script || ''
    handlerLang.value = handler?.lang || defaultLang
    handlerTimeoutEnabled.value = handler?.timeout?.enabled ?? false
    handlerTimeoutSeconds.value = handler?.timeout?.seconds || 30
  }

  // Write config.handler. An enabled switch has to survive its own save: the panel re-reads the node after every
  // write (Flow.vue replaces selectedNode, which re-runs the panel's watch), so returning undefined while the script
  // is still empty erased the handler and flipped the switch straight back - clicking it looked like nothing happened.
  // An empty script is a no-op at run time (the executors run the script only when it is non-empty), so it is written
  // as-is; only switching the handler off removes the key, which is what the undefined is for.
  const handlerBuild = () => handlerEnabled.value
    ? {
        script: handlerScript.value,
        lang: handlerLang.value,
        timeout: {
          enabled: handlerTimeoutEnabled.value,
          seconds: handlerTimeoutSeconds.value
        }
      }
    : undefined

  const handleHandlerToggle = () => onChange()
  const handleHandlerLangChange = () => onChange()
  const handleHandlerScriptChange = (value) => {
    handlerScript.value = value
    onChange()
  }
  const handleHandlerTimeoutToggle = () => onChange()
  const handleHandlerTimeoutChange = (value) => {
    const num = parseInt(value)
    if (!isNaN(num) && num > 0) handlerTimeoutSeconds.value = Math.min(300, Math.max(1, num))
    onChange()
  }

  return {
    handlerEnabled,
    handlerScript,
    handlerLang,
    handlerTimeoutEnabled,
    handlerTimeoutSeconds,
    handlerLoad,
    handlerBuild,
    handleHandlerToggle,
    handleHandlerLangChange,
    handleHandlerScriptChange,
    handleHandlerTimeoutToggle,
    handleHandlerTimeoutChange
  }
}
