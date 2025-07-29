import { z } from "zod";

// When you are looking for type definitions which fully describes the usage take a look into the index.d.ts file.
// Some of the types here aren't supposed to be used as public, they might be defined just for internal state.

const SearchResultsSchema = z.array(z.union([z.number(), z.string()]));

const EnrichedSearchResultsSchema = z.array(
  z.object({
    id: z.union([z.number(), z.string()]),
    doc: z.record(z.any(), z.any()).nullable(),
    highlight: z.string().optional(),
  }),
);

// Export types
export type SearchResults = z.infer<typeof SearchResultsSchema>;
export type EnrichedSearchResults = z.infer<typeof EnrichedSearchResultsSchema>;

// Export schemas for validation
export { SearchResultsSchema, EnrichedSearchResultsSchema };

/**
 * Storage interface for FlexSearch
 */
export interface StorageInterface {
  // Mandatory Initializer
  mount(index: any): Promise<void>;
  open(): Promise<void>;
  close(): void;
  destroy(): Promise<void>;

  // Mandatory Query Tasks
  commit(index: any): Promise<void>;
  get(
    key: string,
    ctx?: string,
    limit?: number,
    offset?: number,
    resolve?: boolean,
    enrich?: boolean,
  ): Promise<SearchResults | EnrichedSearchResults>;
  enrich(ids: SearchResults): Promise<EnrichedSearchResults>;
  has(id: string | number): Promise<boolean>;
  remove(ids: string | number | Array<string | number>): Promise<void>;
  clear(): Promise<void>;

  // Optional Methods
  search?(
    index: any,
    query: string,
    limit?: number,
    offset?: number,
    suggest?: boolean,
    resolve?: boolean,
    enrich?: boolean,
  ): Promise<any>;
  info?(): Promise<any>;
}

export default StorageInterface;
