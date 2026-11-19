import SparkMD5 from 'spark-md5'

const CHUNK = 4 << 20

/** Hex MD5 of a file, read in chunks so large files never load whole. */
export async function md5Hex(file: Blob): Promise<string> {
  const spark = new SparkMD5.ArrayBuffer()
  for (let offset = 0; offset < file.size; offset += CHUNK) {
    spark.append(await file.slice(offset, offset + CHUNK).arrayBuffer())
  }
  return spark.end()
}
