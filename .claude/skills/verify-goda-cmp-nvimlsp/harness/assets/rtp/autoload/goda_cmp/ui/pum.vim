" The UI's own script, with a note of whether the list on display is the last
" one of its request. goda-cmp shows a list again when the last server has
" answered, which resets the selection, so the harness waits for that list.
execute 'source' fnameescape($VERIFY_UI . '/autoload/goda_cmp/ui/pum.vim')
let g:verify_final = v:false
let s:Show = funcref('goda_cmp#ui#pum#show')
function! goda_cmp#ui#pum#show(r) abort
  let shown = s:Show(a:r)
  if shown
    let g:verify_final = a:r.final
  endif
  return shown
endfunction
