/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import {
  createContext,
  useContext,
  type Dispatch,
  type SetStateAction,
} from 'react'

// 上下文与钩子单独成文件：SearchProvider 渲染 CommandMenu，而 CommandMenu 要用
// 这个钩子，三者放在同一个文件会形成模块循环依赖
type SearchContextType = {
  open: boolean
  setOpen: Dispatch<SetStateAction<boolean>>
}

export const SearchContext = createContext<SearchContextType | null>(null)

export function useSearch() {
  const searchContext = useContext(SearchContext)

  if (!searchContext) {
    throw new Error('useSearch has to be used within SearchProvider')
  }

  return searchContext
}
