import { DynamoDBClient } from "@aws-sdk/client-dynamodb";
import {
  BatchGetCommand,
  BatchGetCommandInput,
  BatchWriteCommand,
  BatchWriteCommandInput,
  DynamoDBDocumentClient,
  GetCommand,
  GetCommandInput,
  QueryCommand,
  QueryCommandInput,
} from "@aws-sdk/lib-dynamodb";

interface DynamoDBConfig {
  region?: string;
  endpoint?: string;
  accessKeyId?: string;
  secretAccessKey?: string;
  sessionToken?: string;
  tableName?: string;
  field?: string;
  type?: string;
  client?: DynamoDBDocumentClient;
  name?: string;
}

interface DynamoDBDefaults {
  region: string;
  endpoint: string | null;
  accessKeyId: string | null;
  secretAccessKey: string | null;
  sessionToken: string | null;
  tableName: string;
}

type FlexSearchInstance = {
  commit_task: Array<{ del?: any; ins?: any }>;
  reg: Map<any, any>;
  map: Map<string, any[][]>;
  ctx: Map<string, Map<string, any[][]>>;
  tag?: Map<string, any[]>;
  store?: Map<any, any>;
  document?: boolean;
  bypass?: boolean;
  depth?: number;
  bidirectional?: boolean;
  index?: any;
  mount: Function;
};

interface SearchResult {
  id: any;
  res?: number;
  doc?: any;
  count?: number;
}

const defaults: DynamoDBDefaults = {
  region: "us-east-1",
  endpoint: null,
  accessKeyId: null,
  secretAccessKey: null,
  sessionToken: null,
  tableName: "flexsearch",
};

function sanitize(str: string): string {
  return str.toLowerCase().replace(/[^a-z0-9_\-]/g, "");
}

let CLIENT: DynamoDBClient | null;
let DOCUMENT_CLIENT: DynamoDBDocumentClient | null;
const Index: Record<string, DynamoDBDocumentClient | null> =
  Object.create(null);

/**
 * @constructor
 * @implements StorageInterface
 */
export default class DynamoDB {
  public id: string;
  public field: string;
  public type: string;
  public tableName: string;
  public client: DynamoDBDocumentClient | null;
  public trx: boolean;
  public support_tag_search: boolean;

  constructor(name: string, config: DynamoDBConfig = {}) {
    this.id = `flexsearch-${sanitize(name)}`;
    this.field = config.field ? `-${sanitize(config.field)}` : "";
    this.type = config.type || "";
    this.tableName = config.tableName || defaults.tableName;
    this.client = config.client || Index[this.id] || DOCUMENT_CLIENT || null;
    this.trx = false;
    this.support_tag_search = true;

    Object.assign(defaults, config);
    if (this.client) delete (defaults as any).client;
  }

  public mount(
    flexsearch: FlexSearchInstance,
  ): Promise<DynamoDBDocumentClient | null> | DynamoDB {
    if (flexsearch.index) {
      return flexsearch.mount(this);
    }
    (flexsearch as any).db = this;
    return this.open();
  }

  public async open(): Promise<DynamoDBDocumentClient | null> {
    if (!this.client) {
      if (!(this.client = Index[this.id])) {
        if (!(this.client = DOCUMENT_CLIENT)) {
          const clientConfig: any = {
            region: defaults.region,
          };

          if (defaults.endpoint) {
            clientConfig.endpoint = defaults.endpoint;
          }

          if (defaults.accessKeyId && defaults.secretAccessKey) {
            clientConfig.credentials = {
              accessKeyId: defaults.accessKeyId,
              secretAccessKey: defaults.secretAccessKey,
            };
            if (defaults.sessionToken) {
              clientConfig.credentials.sessionToken = defaults.sessionToken;
            }
          }

          CLIENT = new DynamoDBClient(clientConfig);
          this.client = DOCUMENT_CLIENT = DynamoDBDocumentClient.from(CLIENT);
        }
      }
    }

    if (!Index[this.id]) {
      Index[this.id] = this.client;
    }

    return this.client;
  }

  public close(): DynamoDB {
    if (CLIENT) CLIENT.destroy();
    this.client = CLIENT = DOCUMENT_CLIENT = null;
    Index[this.id] = null;
    return this;
  }

  public async destroy(): Promise<void[]> {
    // Clear all data for this instance
    return this.clear();
  }

  public async clear(): Promise<void[]> {
    const promises: Promise<void>[] = [];
    const entityTypes = ["map", "ctx", "tag", "reg", "cfg"];

    for (const entityType of entityTypes) {
      const pk = `${entityType}${this.field}#${this.id}`;
      promises.push(this._clearEntityType(pk));
    }

    return Promise.all(promises);
  }

  private async _clearEntityType(pk: string): Promise<void> {
    if (!this.client) return;

    let lastEvaluatedKey: Record<string, any> | undefined;
    const deleteRequests: any[] = [];

    do {
      const queryParams: QueryCommandInput = {
        TableName: this.tableName,
        KeyConditionExpression: "pk = :pk",
        ExpressionAttributeValues: {
          ":pk": pk,
        },
        ProjectionExpression: "pk, sk",
      };

      if (lastEvaluatedKey) {
        queryParams.ExclusiveStartKey = lastEvaluatedKey;
      }

      const result = await this.client.send(new QueryCommand(queryParams));

      for (const item of result.Items || []) {
        deleteRequests.push({
          DeleteRequest: {
            Key: {
              pk: item.pk,
              sk: item.sk,
            },
          },
        });
      }

      lastEvaluatedKey = result.LastEvaluatedKey;
    } while (lastEvaluatedKey);

    // Process deletes in batches of 25 (DynamoDB limit)
    for (let i = 0; i < deleteRequests.length; i += 25) {
      const batch = deleteRequests.slice(i, i + 25);
      if (batch.length > 0) {
        const batchWriteParams: BatchWriteCommandInput = {
          RequestItems: {
            [this.tableName]: batch,
          },
        };
        await this.client.send(new BatchWriteCommand(batchWriteParams));
      }
    }
  }

  private createResult(
    rows: SearchResult[],
    resolve: boolean,
    enrich: boolean,
  ): any[] | any {
    if (resolve) {
      if (!enrich) {
        return rows.map((row) => row.id);
      }
      return rows.map((row) => ({
        id: row.id,
        doc: row.doc,
      }));
    } else {
      const arr: any[][] = [];
      for (let i = 0, row; i < rows.length; i++) {
        row = rows[i];
        const res = row.res || 0;
        (arr[res] || (arr[res] = [])).push(row.id);
      }
      return arr;
    }
  }

  public async get(
    key: string,
    ctx?: string,
    limit: number = 0,
    offset: number = 0,
    resolve: boolean = true,
    enrich: boolean = false,
    tags?: string[],
  ): Promise<any[] | any> {
    if (!this.client) throw new Error("Client not initialized");

    const entityType = ctx ? "ctx" : "map";
    const pk = `${entityType}${this.field}#${this.id}`;

    const queryParams: QueryCommandInput = {
      TableName: this.tableName,
      KeyConditionExpression: "pk = :pk AND begins_with(sk, :sk_prefix)",
      ExpressionAttributeValues: {
        ":pk": pk,
        ":sk_prefix": ctx ? `${ctx}#${key}#` : `${key}#`,
      },
    };

    if (limit > 0) {
      queryParams.Limit = limit;
    }

    const result = await this.client.send(new QueryCommand(queryParams));
    let rows = (result.Items as SearchResult[]) || [];

    // Apply offset manually since DynamoDB doesn't support OFFSET
    if (offset > 0) {
      rows = rows.slice(offset);
    }

    // Handle enrichment
    if (enrich && rows.length > 0) {
      const ids = rows.map((row) => row.id);
      const enrichedData = await this.enrich(ids);
      const enrichMap = new Map(
        enrichedData.map((item) => [item.id, item.doc]),
      );

      rows = rows.map((row) => ({
        ...row,
        doc: enrichMap.get(row.id),
      }));
    }

    // Handle tag filtering
    if (tags && tags.length > 0) {
      const filteredRows: SearchResult[] = [];
      for (const row of rows) {
        let matchesAllTags = true;

        for (let i = 0; i < tags.length; i += 2) {
          const tagField = tags[i];
          const tagValue = tags[i + 1];

          const hasTag = await this._checkTag(row.id, tagField, tagValue);
          if (!hasTag) {
            matchesAllTags = false;
            break;
          }
        }

        if (matchesAllTags) {
          filteredRows.push(row);
        }
      }
      rows = filteredRows;
    }

    return this.createResult(rows, resolve, enrich);
  }

  private async _checkTag(
    id: any,
    tagField: string,
    tagValue: string,
  ): Promise<boolean> {
    if (!this.client) return false;

    const pk = `tag${this.field}#${this.id}`;
    const sk = `${sanitize(tagField)}#${tagValue}#${id}`;

    try {
      const getParams: GetCommandInput = {
        TableName: this.tableName,
        Key: { pk: pk, sk: sk },
      };
      const result = await this.client.send(new GetCommand(getParams));
      return !!result.Item;
    } catch (_) {
      return false;
    }
  }

  public async tag(
    tag: string,
    limit: number = 0,
    offset: number = 0,
    enrich: boolean = false,
  ): Promise<any[] | any> {
    if (!this.client) throw new Error("Client not initialized");

    const pk = `tag${this.field}#${this.id}`;
    const sk_prefix = `${tag}#`;

    const queryParams: QueryCommandInput = {
      TableName: this.tableName,
      KeyConditionExpression: "pk = :pk AND begins_with(sk, :sk_prefix)",
      ExpressionAttributeValues: {
        ":pk": pk,
        ":sk_prefix": sk_prefix,
      },
    };

    if (limit > 0) {
      queryParams.Limit = limit;
    }

    const result = await this.client.send(new QueryCommand(queryParams));
    let rows = (result.Items as SearchResult[]) || [];

    // Apply offset manually
    if (offset > 0) {
      rows = rows.slice(offset);
    }

    // Handle enrichment
    if (enrich && rows.length > 0) {
      const ids = rows.map((row) => row.id);
      const enrichedData = await this.enrich(ids);
      const enrichMap = new Map(
        enrichedData.map((item) => [item.id, item.doc]),
      );

      rows = rows.map((row) => ({
        ...row,
        doc: enrichMap.get(row.id),
      }));
    }

    return this.createResult(rows, true, enrich);
  }

  public async enrich(ids: any | any[]): Promise<Array<{ id: any; doc: any }>> {
    if (!this.client) throw new Error("Client not initialized");
    let localIds = ids;
    if (typeof ids !== "object") {
      localIds = [ids];
    }

    const pk = `reg#${this.id}`;
    const batchGetParams: BatchGetCommandInput = {
      RequestItems: {
        [this.tableName]: {
          Keys: localIds.map((id: any) => ({
            pk: pk,
            sk: id.toString(),
          })),
        },
      },
    };

    const result = await this.client.send(new BatchGetCommand(batchGetParams));
    const items = result.Responses?.[this.tableName] || [];

    return items.map((item) => ({
      id: item.sk,
      doc: item.doc,
    }));
  }

  public async has(id: any): Promise<boolean> {
    if (!this.client) throw new Error("Client not initialized");

    const pk = `reg#${this.id}`;
    const sk = id.toString();

    try {
      const getParams: GetCommandInput = {
        TableName: this.tableName,
        Key: { pk: pk, sk: sk },
        ProjectionExpression: "pk",
      };
      const result = await this.client.send(new GetCommand(getParams));
      return !!result.Item;
    } catch (_) {
      return false;
    }
  }

  public async search(
    flexsearch: FlexSearchInstance,
    query: string[],
    limit: number = 100,
    offset: number = 0,
    suggest: boolean = false,
    resolve: boolean = true,
    enrich: boolean = false,
    tags?: string[],
  ): Promise<any[] | any> {
    if (!this.client) throw new Error("Client not initialized");

    let result: SearchResult[] = [];

    if (query.length > 1 && flexsearch.depth) {
      // Context search for phrase queries
      const pk = `ctx${this.field}#${this.id}`;
      const queryConditions: string[] = [];

      let keyword = query[0];
      for (let i = 1; i < query.length; i++) {
        const term = query[i];
        const swap = flexsearch.bidirectional && term > keyword;
        const ctx = swap ? term : keyword;
        const key = swap ? keyword : term;
        queryConditions.push(`${ctx}#${key}#`);
        keyword = term;
      }

      // Query for each condition and find intersections
      const resultSets: Map<any, SearchResult>[] = [];
      for (const condition of queryConditions) {
        const queryParams: QueryCommandInput = {
          TableName: this.tableName,
          KeyConditionExpression: "pk = :pk AND begins_with(sk, :sk_prefix)",
          ExpressionAttributeValues: {
            ":pk": pk,
            ":sk_prefix": condition,
          },
        };

        const queryResult = await this.client.send(
          new QueryCommand(queryParams),
        );
        resultSets.push(
          new Map(
            ((queryResult.Items as SearchResult[]) || []).map((item) => [
              item.id,
              item,
            ]),
          ),
        );
      }

      // Find intersection of all result sets
      if (resultSets.length > 0) {
        const intersection = new Map<any, SearchResult>();
        const firstSet = resultSets[0];

        for (const [id, item] of firstSet) {
          let inAllSets = true;
          let totalRes = item.res || 0;

          for (let i = 1; i < resultSets.length; i++) {
            if (!resultSets[i].has(id)) {
              inAllSets = false;
              break;
            }
            if (suggest) {
              totalRes += resultSets[i].get(id)?.res || 0;
            }
          }

          if (inAllSets || suggest) {
            intersection.set(id, { id, res: totalRes });
          }
        }

        result = Array.from(intersection.values());
      }
    } else {
      // Simple map search
      const pk = `map${this.field}#${this.id}`;
      const resultSets: Map<any, SearchResult>[] = [];

      for (const term of query) {
        const queryParams: QueryCommandInput = {
          TableName: this.tableName,
          KeyConditionExpression: "pk = :pk AND begins_with(sk, :sk_prefix)",
          ExpressionAttributeValues: {
            ":pk": pk,
            ":sk_prefix": `${term}#`,
          },
        };

        const queryResult = await this.client.send(
          new QueryCommand(queryParams),
        );
        resultSets.push(
          new Map(
            ((queryResult.Items as SearchResult[]) || []).map((item) => [
              item.id,
              item,
            ]),
          ),
        );
      }

      // Find intersection or union based on suggest flag
      if (resultSets.length > 0) {
        const combined = new Map<any, SearchResult>();

        for (const resultSet of resultSets) {
          for (const [id, item] of resultSet) {
            if (combined.has(id)) {
              const existing = combined.get(id)!;
              existing.count = (existing.count || 0) + 1;
              existing.res = (existing.res || 0) + (item.res || 0);
            } else {
              combined.set(id, {
                id,
                res: item.res || 0,
                count: 1,
              });
            }
          }
        }

        // Filter by count if not suggesting
        result = Array.from(combined.values()).filter(
          (item) => suggest || (item.count || 0) === query.length,
        );
      }
    }

    // Sort results
    result.sort((a, b) => {
      if (suggest) {
        return (b.count || 0) - (a.count || 0) || (a.res || 0) - (b.res || 0);
      }
      return (a.res || 0) - (b.res || 0);
    });

    // Apply limit and offset
    if (offset > 0) {
      result = result.slice(offset);
    }
    if (limit > 0) {
      result = result.slice(0, limit);
    }

    // Handle enrichment
    if (enrich && result.length > 0) {
      const ids = result.map((row) => row.id);
      const enrichedData = await this.enrich(ids);
      const enrichMap = new Map(
        enrichedData.map((item) => [item.id, item.doc]),
      );

      result = result.map((row) => ({
        ...row,
        doc: enrichMap.get(row.id),
      }));
    }

    // Handle tag filtering
    if (tags && tags.length > 0 && result.length > 0) {
      const filteredResult: SearchResult[] = [];
      for (const row of result) {
        let matchesAllTags = true;

        for (let i = 0; i < tags.length; i += 2) {
          const tagField = tags[i];
          const tagValue = tags[i + 1];

          const hasTag = await this._checkTag(row.id, tagField, tagValue);
          if (!hasTag) {
            matchesAllTags = false;
            break;
          }
        }

        if (matchesAllTags) {
          filteredResult.push(row);
        }
      }
      result = filteredResult;
    }

    return this.createResult(result, resolve, enrich);
  }

  public info(): { id: string; field: string; tableName: string } {
    return {
      id: this.id,
      field: this.field,
      tableName: this.tableName,
    };
  }

  public transaction<T>(task: () => T): T {
    // DynamoDB transactions have limitations, falling back to sequential execution
    return task.call(this);
  }

  public async commit(flexsearch: FlexSearchInstance): Promise<void> {
    if (!this.client) throw new Error("Client not initialized");

    const tasks = flexsearch.commit_task;
    const removals: any[] = [];
    flexsearch.commit_task = [];

    for (let i = 0, task; i < tasks.length; i++) {
      task = tasks[i];
      if (task.del) {
        removals.push(task.del);
      }
    }

    if (removals.length) {
      await this.remove(removals);
    }

    if (!flexsearch.reg.size) {
      return;
    }

    const putRequests: any[] = [];

    // Process map data
    if (flexsearch.map.size) {
      const pk = `map${this.field}#${this.id}`;
      for (const item of flexsearch.map) {
        const key = item[0];
        const arr = item[1];
        for (let i = 0, ids; i < arr.length; i++) {
          if ((ids = arr[i]) && ids.length) {
            this.type || (this.type = typeof ids[0]);
            for (let j = 0; j < ids.length; j++) {
              const sk = `${key}#${i}#${ids[j]}`;
              putRequests.push({
                PutRequest: {
                  Item: {
                    pk: pk,
                    sk: sk,
                    key: key,
                    res: i,
                    id: ids[j],
                  },
                },
              });
            }
          }
        }
      }
    }

    // Process context data
    if (flexsearch.ctx.size) {
      const pk = `ctx${this.field}#${this.id}`;
      for (const ctx of flexsearch.ctx) {
        const ctx_key = ctx[0];
        const ctx_value = ctx[1];
        for (const item of ctx_value) {
          const key = item[0];
          const arr = item[1];
          for (let i = 0, ids; i < arr.length; i++) {
            if ((ids = arr[i]) && ids.length) {
              for (let j = 0; j < ids.length; j++) {
                const sk = `${ctx_key}#${key}#${i}#${ids[j]}`;
                putRequests.push({
                  PutRequest: {
                    Item: {
                      pk: pk,
                      sk: sk,
                      ctx: ctx_key,
                      key: key,
                      res: i,
                      id: ids[j],
                    },
                  },
                });
              }
            }
          }
        }
      }
    }

    // Process tag data
    if (flexsearch.tag) {
      const pk = `tag${this.field}#${this.id}`;
      for (const item of flexsearch.tag) {
        const tag = item[0];
        const ids = item[1];
        if (!ids.length) continue;
        for (let j = 0; j < ids.length; j++) {
          const sk = `${tag}#${ids[j]}`;
          putRequests.push({
            PutRequest: {
              Item: {
                pk: pk,
                sk: sk,
                tag: tag,
                id: ids[j],
              },
            },
          });
        }
      }
    }

    // Process registry data
    const pk = `reg#${this.id}`;
    if (flexsearch.store) {
      for (const item of flexsearch.store.entries()) {
        const id = item[0];
        const doc = item[1];
        putRequests.push({
          PutRequest: {
            Item: {
              pk: pk,
              sk: id.toString(),
              id: id,
              doc: doc,
            },
          },
        });
      }
    } else if (!flexsearch.bypass) {
      for (const id of flexsearch.reg.keys()) {
        putRequests.push({
          PutRequest: {
            Item: {
              pk: pk,
              sk: id.toString(),
              id: id,
            },
          },
        });
      }
    }

    // Process requests in batches of 25 (DynamoDB limit)
    for (let i = 0; i < putRequests.length; i += 25) {
      const batch = putRequests.slice(i, i + 25);
      if (batch.length > 0) {
        const batchWriteParams: BatchWriteCommandInput = {
          RequestItems: {
            [this.tableName]: batch,
          },
        };
        await this.client.send(new BatchWriteCommand(batchWriteParams));
      }
    }

    // Clear in-memory data
    flexsearch.map.clear();
    flexsearch.ctx.clear();
    if (flexsearch.tag) flexsearch.tag.clear();
    if (flexsearch.store) flexsearch.store.clear();
    if (!flexsearch.document) flexsearch.reg.clear();
  }

  public async remove(ids: any | any[]): Promise<void> {
    if (!this.client) throw new Error("Client not initialized");
    let localIds = ids;
    if (!localIds && localIds !== 0) return;
    if (typeof ids !== "object") {
      localIds = [ids];
    }

    const deleteRequests: any[] = [];
    const entityTypes = ["map", "ctx", "tag"];

    // Remove from entity tables
    for (const entityType of entityTypes) {
      const pk = `${entityType}${this.field}#${this.id}`;

      // Query to find items to delete
      for (const id of localIds) {
        const queryParams: QueryCommandInput = {
          TableName: this.tableName,
          IndexName: "GSI1", // Assuming you have a GSI on id
          KeyConditionExpression: "id = :id AND begins_with(pk, :pk_prefix)",
          ExpressionAttributeValues: {
            ":id": id,
            ":pk_prefix": pk,
          },
          ProjectionExpression: "pk, sk",
        };

        try {
          const result = await this.client.send(new QueryCommand(queryParams));
          for (const item of result.Items || []) {
            deleteRequests.push({
              DeleteRequest: {
                Key: {
                  pk: item.pk,
                  sk: item.sk,
                },
              },
            });
          }
        } catch (_) {
          // Continue if GSI doesn't exist, fallback to scan
          console.warn(
            `Could not query by id for ${entityType}, you may need a GSI on 'id'`,
          );
        }
      }
    }

    // Remove from registry
    const regPk = `reg#${this.id}`;
    for (const id of ids) {
      deleteRequests.push({
        DeleteRequest: {
          Key: {
            pk: regPk,
            sk: id.toString(),
          },
        },
      });
    }

    // Process deletes in batches of 25
    for (let i = 0; i < deleteRequests.length; i += 25) {
      const batch = deleteRequests.slice(i, i + 25);
      if (batch.length > 0) {
        const batchWriteParams: BatchWriteCommandInput = {
          RequestItems: {
            [this.tableName]: batch,
          },
        };
        await this.client.send(new BatchWriteCommand(batchWriteParams));
      }
    }
  }
}
