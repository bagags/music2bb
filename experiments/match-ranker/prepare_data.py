"""把 music2bb 的原始决策数据整理成训练可用的 TSV。

music2bb 目前还没有内置导出训练数据的功能。这个脚本展示期望的输入和输出格式，
方便你后续在主程序里实现数据导出。

用法：
    python prepare_data.py --raw data/raw_decisions.jsonl --out data/ranker_samples.tsv
"""

import argparse
import json
import os

import pandas as pd


def parse_raw_jsonl(path: str) -> pd.DataFrame:
    """解析 music2bb 可能输出的原始决策 JSONL。

    期望每一行是一个 JSON 对象，例如：
    {
      "query": "七里香 周杰伦",
      "candidates": [
        {
          "bvid": "BV1xx1",
          "title_score": 95,
          "artist_score": 100,
          "quality_score": 80,
          "official_score": 100,
          "pop_score": 90,
          "up_score": 80,
          "selected": 1
        },
        ...
      ]
    }
    """
    rows = []
    with open(path, "r", encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            record = json.loads(line)
            query = record.get("query", "")
            for cand in record.get("candidates", []):
                rows.append(
                    {
                        "query": query,
                        "video_bvid": cand.get("bvid", ""),
                        "video_title": cand.get("title", ""),
                        "uploader": cand.get("uploader", ""),
                        "is_official": int(cand.get("is_official", 0)),
                        "is_verified": int(cand.get("is_verified", 0)),
                        "title_score": cand.get("title_score", 0),
                        "artist_score": cand.get("artist_score", 0),
                        "quality_score": cand.get("quality_score", 0),
                        "official_score": cand.get("official_score", 0),
                        "pop_score": cand.get("pop_score", 0),
                        "up_score": cand.get("up_score", 0),
                        "selected": int(cand.get("selected", 0)),
                    }
                )
    return pd.DataFrame(rows)


def main():
    parser = argparse.ArgumentParser(description="准备 music2bb 训练数据")
    parser.add_argument("--raw", required=True, help="原始决策 JSONL 路径")
    parser.add_argument(
        "--out",
        default="data/ranker_samples.tsv",
        help="输出 TSV 路径",
    )
    args = parser.parse_args()

    df = parse_raw_jsonl(args.raw)
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    df.to_csv(args.out, sep="\t", index=False)
    print(f"已生成 {len(df)} 条样本：{args.out}")


if __name__ == "__main__":
    main()
